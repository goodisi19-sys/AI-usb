package main

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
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
var homePage []byte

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

func adb(path string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var output bytes.Buffer
	cmd := exec.CommandContext(ctx, path, append([]string{"-H", "127.0.0.1", "-P", "5037"}, args...)...)
	cmd.Stdout = &output
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return strings.TrimSpace(output.String()), nil
}

func findUSB(output string) (string, error) {
	var serial string
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] == "List" {
			continue
		}
		isUSB := false
		for _, field := range fields[2:] {
			isUSB = isUSB || strings.HasPrefix(field, "usb:")
		}
		if !isUSB {
			continue
		}
		if fields[1] != "device" {
			return "", fmt.Errorf("USB-устройство: %s. Проверьте отладку и подтверждение на телефоне", fields[1])
		}
		if serial != "" {
			return "", errors.New("Оставьте подключённым один USB-смартфон")
		}
		serial = fields[0]
	}
	if serial == "" {
		return "", errors.New("USB-смартфон не найден. Проверьте кабель, USB-отладку и драйвер")
	}
	return serial, nil
}

func connect(path, serial, key string) (string, func(), error) {
	if result, err := adb(path, "-s", serial, "shell", "pm", "path", "com.usaibrowser.bridge"); err != nil || !strings.HasPrefix(result, "package:") {
		return "", nil, errors.New("Установите USB AI Bridge на смартфон")
	}
	port, err := adb(path, "-s", serial, "forward", "tcp:0", "tcp:38471")
	if err != nil {
		return "", nil, errors.New("Не удалось создать ADB USB Forward")
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return "", nil, errors.New("ADB вернул недопустимый порт")
	}
	cleanup := func() { adb(path, "-s", serial, "forward", "--remove", "tcp:"+port) }
	result, err := adb(path, "-s", serial, "shell", "am", "start", "-n", androidActivity, "--es", "session", key)
	if err != nil || strings.Contains(result, "Error") {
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

func forwardExists(path, serial, endpoint string) bool {
	_, port, err := net.SplitHostPort(endpoint)
	if err != nil {
		return false
	}
	output, err := adb(path, "forward", "--list")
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

func waitForPhone(path string) (string, error) {
	output, err := adb(path, "devices", "-l")
	if err != nil {
		return "", errors.New("ADB не отвечает. Проверьте доступность adb.exe и ограничения организации")
	}
	return findUSB(output)
}

func monitor(ctx context.Context, path, key string, b *bridge, listener net.Listener) {
	var endpoint, serial, last string
	cleanup := func() {}
	defer func() { cleanup() }()
	report := func(message string) {
		if message != last {
			fmt.Println(message)
			last = message
		}
	}
	for ctx.Err() == nil {
		device, err := waitForPhone(path)
		if err != nil || device != serial {
			b.configure("", "")
			cleanup()
			endpoint, serial = "", ""
			cleanup = func() {}
		}
		switch {
		case err != nil:
			report(err.Error())
		case endpoint == "":
			var release func()
			endpoint, release, err = connect(path, device, key)
			if err != nil {
				report(err.Error())
			} else {
				serial, cleanup = device, release
				report("USB-подключение установлено. Нажмите «Запустить» в USB AI Bridge")
			}
		case probe(endpoint, key):
			b.configure(endpoint, key)
			report("Android-сервис запущен. Локальный прокси: " + listener.Addr().String())
		default:
			b.configure("", "")
			if forwardExists(path, serial, endpoint) {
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

func browserArgs(profile, proxy, home string) []string {
	return []string{
		"--user-data-dir=" + profile,
		"--proxy-server=socks5://" + proxy,
		"--proxy-bypass-list=<-loopback>",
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
	lock := filepath.Join(root, "launcher.lock")
	file, err := os.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errors.New("Профиль занят или папка недоступна для записи")
	}
	file.Close()
	defer os.Remove(lock)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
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
		monitor(ctx, adbPath, hex.EncodeToString(key[:]), b, listener)
	}()
	cmd := exec.Command(chrome, browserArgs(filepath.Join(root, "profile"), listener.Addr().String(), "data:text/html;base64,"+base64.StdEncoding.EncodeToString(homePage))...)
	err = cmd.Run()
	cancel()
	<-done
	return err
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, "Нажмите Enter для выхода.")
		fmt.Scanln()
		os.Exit(1)
	}
}
