package main

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed home.html
var homePage string

//go:embed assets/usb-ai.png
var brandIcon []byte

const androidActivity = "com.usaibrowser.bridge/.MainActivity"

type bridge struct {
	mu       sync.Mutex
	endpoint string
	key      string
	clients  map[net.Conn]struct{}
}

func (b *bridge) configure(endpoint, key string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.endpoint == endpoint && b.key == key {
		return
	}
	for client := range b.clients {
		client.Close()
	}
	b.endpoint, b.key = endpoint, key
}

func (b *bridge) handle(client net.Conn) {
	defer client.Close()
	b.mu.Lock()
	endpoint, key := b.endpoint, b.key
	if endpoint == "" {
		b.mu.Unlock()
		return
	}
	if b.clients == nil {
		b.clients = make(map[net.Conn]struct{})
	}
	b.clients[client] = struct{}{}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.clients, client)
		b.mu.Unlock()
	}()
	remote, err := net.DialTimeout("tcp4", endpoint, 3*time.Second)
	if err != nil {
		return
	}
	defer remote.Close()
	remote.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(remote, key); err != nil {
		return
	}
	var status [1]byte
	if _, err := io.ReadFull(remote, status[:]); err != nil || status[0] != 1 {
		return
	}
	remote.SetDeadline(time.Time{})
	finished := make(chan struct{})
	go func() {
		io.Copy(remote, client)
		remote.Close()
		close(finished)
	}()
	io.Copy(client, remote)
	client.Close()
	<-finished
}

func (b *bridge) serve(listener net.Listener) {
	slots := make(chan struct{}, 64)
	for {
		client, err := listener.Accept()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				b.handle(client)
			}()
		default:
			client.Close()
		}
	}
}

func adb(parent context.Context, path string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	var output, diagnostic bytes.Buffer
	// Use the local socket form so ADB can start its daemon when needed.
	cmd := exec.CommandContext(ctx, path, append([]string{"-L", "tcp:5037"}, args...)...)
	quietChild(cmd)
	cmd.WaitDelay = time.Second
	cmd.Stdout = &output
	cmd.Stderr = &diagnostic
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(diagnostic.String()))
	}
	return strings.TrimSpace(output.String()), nil
}

func connect(ctx context.Context, path, serial, key string) (string, func(), error) {
	if result, err := adb(ctx, path, "-s", serial, "shell", "pm", "path", "com.usaibrowser.bridge"); err != nil || !strings.HasPrefix(result, "package:") {
		return "", nil, errors.New("Установите USB AI Bridge на смартфон")
	}
	port, err := adb(ctx, path, "-s", serial, "forward", "tcp:0", "tcp:38471")
	if err != nil {
		return "", nil, errors.New("Не удалось создать ADB USB Forward")
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return "", nil, errors.New("ADB вернул недопустимый порт")
	}
	cleanup := func() {
		release, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		adb(release, path, "-s", serial, "forward", "--remove", "tcp:"+port)
	}
	result, err := adb(ctx, path, "-s", serial, "shell", "am", "start", "-W", "-n", androidActivity, "--es", "session", key)
	if err != nil || !strings.Contains(result, "Status: ok") {
		cleanup()
		return "", nil, errors.New("Не удалось открыть USB AI Bridge на телефоне")
	}
	return net.JoinHostPort("127.0.0.1", port), cleanup, nil
}

func probe(endpoint, key string) bool {
	conn, err := net.DialTimeout("tcp4", endpoint, time.Second)
	if err != nil {
		return false
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(time.Second))
	if _, err := io.WriteString(conn, key); err != nil {
		return false
	}
	var status [1]byte
	_, err = io.ReadFull(conn, status[:])
	return err == nil && status[0] == 1
}

func forwardExists(ctx context.Context, path, serial, endpoint string) bool {
	_, port, err := net.SplitHostPort(endpoint)
	if err != nil {
		return false
	}
	output, err := adb(ctx, path, "forward", "--list")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[0] == serial && fields[1] == "tcp:"+port && fields[2] == "tcp:38471" {
			return true
		}
	}
	return false
}

func waitForPhone(ctx context.Context, path string) (string, error) {
	return selectUSB(func(args ...string) (string, error) {
		return adb(ctx, path, args...)
	})
}

func selectUSB(query func(...string) (string, error)) (string, error) {
	// The Windows ADB USB backend can omit the devpath in "devices -l".
	// Ask ADB to select a USB transport rather than interpreting that field.
	serial, err := query("-d", "get-serialno")
	if err != nil {
		reason := strings.ToLower(err.Error())
		switch {
		case strings.Contains(reason, "unauthorized"):
			return "", errors.New("Подтвердите запрос «Разрешить отладку по USB?» на разблокированном телефоне")
		case strings.Contains(reason, "offline"):
			return "", errors.New("Телефон не отвечает по ADB. Переподключите USB-кабель")
		case strings.Contains(reason, "more than one"):
			return "", errors.New("Оставьте подключённым один USB-смартфон")
		case strings.Contains(reason, "no devices"), strings.Contains(reason, "no device"), strings.Contains(reason, "not found"):
			return "", errors.New("USB-смартфон не найден. Проверьте кабель передачи данных, USB-отладку и Windows-драйвер ADB")
		default:
			return "", errors.New("ADB не отвечает. Проверьте доступность adb.exe и ограничения организации")
		}
	}
	if serial == "" || serial == "unknown" || len(strings.Fields(serial)) != 1 {
		return "", errors.New("ADB не вернул идентификатор USB-смартфона")
	}
	state, err := query("-s", serial, "get-state")
	if err != nil || state != "device" {
		return "", errors.New("USB-смартфон обнаружен. Разблокируйте его и подтвердите USB-отладку")
	}
	return serial, nil
}

func monitor(ctx context.Context, path, key string, b *bridge, report func(string)) {
	var endpoint, serial string
	consecutiveFailures := 0
	cleanup := func() {}
	defer func() { cleanup() }()
	for ctx.Err() == nil {
		device, err := waitForPhone(ctx, path)
		if err != nil && endpoint != "" && probe(endpoint, key) {
			// The authenticated USB forward is still usable even if ADB discovery timed out.
			device, err = serial, nil
		}
		if err != nil || device != serial {
			b.configure("", "")
			cleanup()
			endpoint, serial = "", ""
			consecutiveFailures = 0
			cleanup = func() {}
		}
		switch {
		case err != nil:
			report(err.Error())
		case endpoint == "":
			var release func()
			endpoint, release, err = connect(ctx, path, device, key)
			if err != nil {
				report(err.Error())
			} else {
				serial, cleanup = device, release
				report("USB-подключение установлено. Нажмите «Запустить» в USB AI Bridge")
			}
		case probe(endpoint, key):
			consecutiveFailures = 0
			b.configure(endpoint, key)
			report("USB-мост подключён. Можно открывать сайты через телефон")
		default:
			consecutiveFailures++
			if consecutiveFailures == 1 {
				report("Проверка USB-моста задержалась. Повторяем")
				break
			}
			b.configure("", "")
			if forwardExists(ctx, path, serial, endpoint) {
				report("Android-сервис недоступен. Проверьте USB AI Bridge на смартфоне")
			} else {
				cleanup()
				endpoint, serial = "", ""
				cleanup = func() {}
				report("USB-канал прерван. Повторное подключение")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func browserArgs(profile, proxy, home string, localStatus ...string) []string {
	bypass := "<-loopback>"
	if len(localStatus) == 1 {
		bypass += ";" + localStatus[0]
	}
	return []string{
		"--user-data-dir=" + profile,
		"--proxy-server=socks5://" + proxy,
		"--proxy-bypass-list=" + bypass,
		"--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1",
		"--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
		"--disable-quic", "--disable-background-networking", "--no-first-run",
		"--no-default-browser-check", home,
	}
}

func run() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	root := filepath.Dir(exe)
	chrome := filepath.Join(root, "browser", "chrome.exe")
	adbPath := filepath.Join(root, "adb", "adb.exe")
	for _, file := range []string{chrome, adbPath} {
		if _, err := os.Stat(file); err != nil {
			return fmt.Errorf("Компонент недоступен: %s", filepath.Base(file))
		}
	}
	// Prevent a second launcher from handing its URL to an existing browser
	// process with a different proxy configuration.
	release, err := acquireProfile(filepath.Join(root, "launcher.lock"))
	if err != nil {
		return err
	}
	defer release()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	statusListener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer statusListener.Close()
	status := &launcherStatus{}
	status.publish("Ищем телефон по USB…")
	server := status.serve(statusListener)
	defer server.Close()
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return err
	}
	b := &bridge{}
	go b.serve(listener)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		monitor(ctx, adbPath, hex.EncodeToString(key[:]), b, status.publish)
	}()
	cmd := exec.Command(chrome, browserArgs(filepath.Join(root, "profile"), listener.Addr().String(), "http://"+statusListener.Addr().String()+"/", statusListener.Addr().String())...)
	err = cmd.Run()
	cancel()
	<-done
	if err != nil {
		return fmt.Errorf("Не удалось запустить Chromium: %w", err)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		showError(err)
		os.Exit(1)
	}
}
