// Package admin is the LAN-only listener of DESIGN.md "Listeners": metrics and health, nothing else.
package admin

import (
	"io"
	"log"
	"net/http"
	"time"
)

// NewServer serves GET /metrics with the given handler and GET /healthz; everything else is a 404.
// Its ErrorLog discards everything, like the public server's, to keep peer addresses out of the logs.
func NewServer(addr string, metrics http.Handler) *http.Server {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", metrics)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "ok")
	})

	return &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second, // a scrape can be larger than a pixel response
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    8 << 10,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
}
