package main

import (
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
	for _, tc := range []struct{ listing, want string }{
		{"List of devices attached\n127.0.0.1:5555 device transport_id:1\nABC device usb:2-1 transport_id:2", "ABC"},
		{"ABC unauthorized usb:2-1 transport_id:2", ""},
		{"ABC device usb:2-1\nDEF device usb:2-2", ""},
		{"127.0.0.1:5555 device transport_id:1", ""},
	} {
		got, err := findUSB(tc.listing)
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Fatalf("findUSB: %q, %v", got, err)
		}
	}
}
