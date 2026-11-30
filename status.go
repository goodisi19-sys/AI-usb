package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

type launcherStatus struct {
	message atomic.Value
}

func (s *launcherStatus) publish(message string) {
	s.message.Store(message)
}

func (s *launcherStatus) serve(listener net.Listener) *http.Server {
	host := listener.Addr().String()
	server := &http.Server{
		ReadHeaderTimeout: 2 * time.Second,
		WriteTimeout:      2 * time.Second,
		IdleTimeout:       10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != host || r.Method != http.MethodGet {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
			switch r.URL.Path {
			case "/":
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'")
				io.WriteString(w, homePage)
			case "/icon.png":
				w.Header().Set("Content-Type", "image/png")
				w.Write(brandIcon)
			case "/status":
				w.Header().Set("Content-Type", "application/json")
				message, _ := s.message.Load().(string)
				json.NewEncoder(w).Encode(map[string]string{"message": message})
			case "/status.js":
				w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
				io.WriteString(w, `const label = document.querySelector("#usb-status");
async function refresh() {
    try {
        const response = await fetch("/status", {cache: "no-store"});
        if (!response.ok) throw new Error("status");
        const status = await response.json();
        if (label.textContent !== status.message) label.textContent = status.message;
    } catch {
        label.textContent = "Связь с лаунчером прервалась. Запустите USB AI Browser снова.";
    }
    setTimeout(refresh, 2000);
}
refresh();`)
			default:
				http.NotFound(w, r)
			}
		}),
	}
	go server.Serve(listener)
	return server
}
