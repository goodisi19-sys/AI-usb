package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestChromeProxyAndNoDirectFallback(t *testing.T) {
	chrome := os.Getenv("USBAI_TEST_CHROME")
	if chrome == "" {
		t.Skip("USBAI_TEST_CHROME is unset")
	}
	var direct atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		direct.Add(1)
		fmt.Fprint(w, "DIRECT-ORIGIN")
	}))
	defer origin.Close()

	local, mockPhone := listenForTest(t), listenForTest(t)
	state := &bridge{}
	go state.serve(local)
	go func() {
		for {
			conn, err := mockPhone.Accept()
			if err != nil {
				return
			}
			go simulatePhoneHTTP(conn)
		}
	}()
	statusListener := listenForTest(t)
	status := &launcherStatus{}
	status.publish("Ready")
	server := status.serve(statusListener)
	defer server.Close()
	load := func(url string, expectDisconnected bool) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		args := []string{"--headless", "--disable-gpu", "--enable-logging=stderr", "--dump-dom"}
		if os.Getenv("USBAI_TEST_NO_SANDBOX") == "1" {
			args = append(args, "--no-sandbox")
		}
		args = append(args, browserArgs(t.TempDir(), local.Addr().String(), url, statusListener.Addr().String())...)
		data, err := exec.CommandContext(ctx, chrome, args...).CombinedOutput()
		output := string(data)
		if expectDisconnected && (strings.Contains(output, "ERR_SOCKS_CONNECTION_FAILED") ||
			strings.Contains(output, "ERR_PROXY_CONNECTION_FAILED") ||
			strings.Contains(output, "ERR_CONNECTION_CLOSED") ||
			strings.Contains(output, "ERR_CONNECTION_RESET") ||
			strings.Contains(output, "ERR_CONNECTION_ABORTED")) {
			return output
		}
		if err != nil || expectDisconnected {
			t.Fatalf("Chrome launch/navigation: %v\n%s", err, output)
		}
		return output
	}

	state.configure(mockPhone.Addr().String(), strings.Repeat("a", 64))
	if got := load("http://usb-ai-browser.invalid/", false); !strings.Contains(got, "PHONE-DOMAIN-RECEIVED") {
		t.Fatal("SOCKS5 did not receive unresolved domain")
	}

	state.configure("", "")
	if got := load("http://"+statusListener.Addr().String()+"/", false); !strings.Contains(got, "usb-status") {
		t.Fatal("the local status page was unavailable with the bridge disconnected")
	}
	if got := load(origin.URL, true); strings.Contains(got, "DIRECT-ORIGIN") || direct.Load() != 0 {
		t.Fatal("Chrome connected directly when the bridge was unavailable")
	}
}

func simulatePhoneHTTP(conn net.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	r := bufio.NewReader(conn)
	key := make([]byte, 64)
	if _, err := io.ReadFull(r, key); err != nil || string(key) != strings.Repeat("a", 64) {
		return
	}
	conn.Write([]byte{1})
	greeting := make([]byte, 3)
	if _, err := io.ReadFull(r, greeting); err != nil || string(greeting) != "\x05\x01\x00" {
		return
	}
	conn.Write([]byte{5, 0})
	header := make([]byte, 5)
	if _, err := io.ReadFull(r, header); err != nil || string(header[:4]) != "\x05\x01\x00\x03" {
		return
	}
	hostAndPort := make([]byte, int(header[4])+2)
	if _, err := io.ReadFull(r, hostAndPort); err != nil ||
		string(hostAndPort[:len(hostAndPort)-2]) != "usb-ai-browser.invalid" {
		return
	}
	conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	req, err := http.ReadRequest(r)
	if err != nil {
		return
	}
	defer req.Body.Close()
	body := "<html><body>PHONE-DOMAIN-RECEIVED</body></html>"
	fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Type: text/html\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
}
