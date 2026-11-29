package main

import (
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func listenForTest(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	return listener
}

func openForTest(t *testing.T, listener net.Listener) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp4", listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	return conn
}

func TestRelayRejectsMissingAndUnauthenticatedBridge(t *testing.T) {
	local, remote := listenForTest(t), listenForTest(t)
	state := &bridge{}
	go state.serve(local)
	client := openForTest(t, local)
	var reply [1]byte
	if _, err := client.Read(reply[:]); err != io.EOF {
		t.Fatalf("wanted EOF, got %v", err)
	}

	state.configure(remote.Addr().String(), strings.Repeat("a", 64))
	serverDone := make(chan error, 1)
	go func() {
		conn, err := remote.Accept()
		if err != nil {
			serverDone <- err
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(time.Second))
		var key [64]byte
		if _, err = io.ReadFull(conn, key[:]); err == nil {
			_, err = conn.Write([]byte{0})
		}
		serverDone <- err
	}()
	client = openForTest(t, local)
	if _, err := client.Read(reply[:]); err != io.EOF {
		t.Fatalf("wanted EOF, got %v", err)
	}
	if err := <-serverDone; err != nil {
		t.Fatal(err)
	}
}

func TestRelayRestoresConnection(t *testing.T) {
	local := listenForTest(t)
	state := &bridge{}
	go state.serve(local)
	key := strings.Repeat("a", 64)
	for _, request := range []string{"first", "second"} {
		remote := listenForTest(t)
		state.configure(remote.Addr().String(), key)
		go func() {
			conn, err := remote.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(time.Second))
			requestAndKey := make([]byte, 64)
			if _, err := io.ReadFull(conn, requestAndKey); err != nil || string(requestAndKey) != key {
				return
			}
			if _, err := conn.Write([]byte{1}); err != nil {
				return
			}
			io.Copy(conn, conn)
		}()
		client := openForTest(t, local)
		if _, err := io.WriteString(client, request); err != nil {
			t.Fatal(err)
		}
		response := make([]byte, len(request))
		if _, err := io.ReadFull(client, response); err != nil || string(response) != request {
			t.Fatalf("reply %q, %v", response, err)
		}
		client.Close()
		remote.Close()
		state.configure("", "")
	}
}

func TestUSBDiscovery(t *testing.T) {
	got, err := selectUSB(func(args ...string) (string, error) {
		switch strings.Join(args, " ") {
		case "-d get-serialno":
			return "WindowsUSB", nil
		case "-s WindowsUSB get-state":
			return "device", nil
		default:
			t.Fatalf("unexpected command: %q", args)
			return "", nil
		}
	})
	if got != "WindowsUSB" || err != nil {
		t.Fatalf("selectUSB: %q, %v", got, err)
	}
}

func TestUSBDiscoveryDiagnostics(t *testing.T) {
	for _, tc := range []struct{ reason, message string }{
		{"adb: no devices/emulators found", "USB-смартфон не найден"},
		{"adb: device unauthorized", "Разрешить отладку по USB"},
		{"adb: more than one device", "один USB-смартфон"},
		{"adb: device offline", "не отвечает по ADB"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			serial, err := selectUSB(func(args ...string) (string, error) {
				if strings.Join(args, " ") != "-d get-serialno" {
					t.Fatalf("unexpected command: %q", args)
				}
				return "", errors.New(tc.reason)
			})
			if serial != "" || err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("selectUSB: %q, %v", serial, err)
			}
		})
	}
}

func TestHomeURLFitsWindowsCommandLine(t *testing.T) {
	// Reserve room for the browser path, profile path, and flags.
	if size := len(homeURL()); size >= 24*1024 {
		t.Fatalf("home page passed to Chromium is too large: %d bytes", size)
	}
}
