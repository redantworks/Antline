package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

func TestNewServerTimeouts(t *testing.T) {
	srv := newServer(http.NotFoundHandler())
	if srv.ReadHeaderTimeout <= 0 || srv.ReadTimeout <= 0 || srv.IdleTimeout <= 0 {
		t.Fatalf("read and idle timeouts must be set: %+v", srv)
	}
	if srv.WriteTimeout != 0 {
		t.Fatalf("global WriteTimeout would cut SSE streams, got %v", srv.WriteTimeout)
	}
}

// startSlow serves h, cancels the server context once a request is in flight,
// and returns the client's result and serve's result.
func startSlow(t *testing.T, grace time.Duration, release <-chan struct{}) (<-chan string, <-chan error) {
	t.Helper()
	started := make(chan struct{})
	srv := newServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		_, _ = io.WriteString(w, "done")
	}))
	ln := listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- serve(ctx, srv, ln, grace) }()

	body := make(chan string, 1)
	go func() {
		client := http.Client{Timeout: 5 * time.Second}
		res, err := client.Get("http://" + ln.Addr().String())
		if err != nil {
			body <- "error"
			return
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			body <- "error"
			return
		}
		body <- string(b)
	}()
	<-started
	cancel()
	return body, served
}

func TestServeWaitsForInFlightRequests(t *testing.T) {
	release := make(chan struct{})
	body, served := startSlow(t, 5*time.Second, release)

	select {
	case err := <-served:
		t.Fatalf("serve returned with a request in flight: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if got := <-body; got != "done" {
		t.Fatalf("in-flight request got %q", got)
	}
	if err := <-served; err != nil {
		t.Fatalf("serve: %v", err)
	}
}

func TestServeGivesUpAfterGrace(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	body, served := startSlow(t, 20*time.Millisecond, release)

	if err := <-served; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
	if got := <-body; got != "error" {
		t.Fatalf("stuck request must be cut, got %q", got)
	}
}

func TestServeReportsListenerFailure(t *testing.T) {
	ln := listen(t)
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if err := serve(context.Background(), newServer(http.NotFoundHandler()), ln, time.Second); err == nil {
		t.Fatal("want an error from a closed listener")
	}
}

func TestWriteDeadlineCutsSlowResponses(t *testing.T) {
	h := withWriteDeadline(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(60 * time.Millisecond)
		_, _ = io.WriteString(w, "late")
	}), 10*time.Millisecond)
	ln := listen(t)
	srv := &http.Server{Handler: h, ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	client := http.Client{Timeout: 5 * time.Second}
	res, err := client.Get("http://" + ln.Addr().String())
	if err == nil {
		res.Body.Close()
		t.Fatalf("response past the deadline was delivered: %d", res.StatusCode)
	}
}
