package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

const (
	readHeaderTimeout = 10 * time.Second
	readTimeout       = time.Minute // large enough for an 8 MiB upload
	writeTimeout      = 2 * time.Minute
	idleTimeout       = 2 * time.Minute
	shutdownTimeout   = 15 * time.Second
)

// newServer has no global WriteTimeout because it would cut SSE streams.
// The write deadline is set per request instead; a streaming handler lifts it
// with http.NewResponseController(w).SetWriteDeadline(time.Time{}).
func newServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           withWriteDeadline(h, writeTimeout),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		IdleTimeout:       idleTimeout,
	}
}

func withWriteDeadline(next http.Handler, d time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(d)); err != nil {
			http.Error(w, "cannot set write deadline", http.StatusInternalServerError)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// serve runs srv until ctx is cancelled, then gives in-flight requests up to
// grace to finish before closing their connections.
func serve(ctx context.Context, srv *http.Server, ln net.Listener, grace time.Duration) error {
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	sctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		return errors.Join(fmt.Errorf("shutdown: %w", err), srv.Close())
	}
	return nil
}
