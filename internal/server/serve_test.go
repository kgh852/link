package server_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/kgh852/link/internal/server"
)

func listen(t *testing.T) net.Listener {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

func status(ctx context.Context, url string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	return resp.StatusCode, resp.Body.Close()
}

func TestServeDrainsThenFinishesInFlightRequests(t *testing.T) {
	readiness := server.NewReadiness()
	release := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/slow", func(w http.ResponseWriter, _ *http.Request) {
		<-release
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if readiness.Ready(r.Context()) != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	ln := listen(t)
	base := "http://" + ln.Addr().String()

	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- server.Serve(ctx, server.Shutdown{
			Readiness:  readiness,
			DrainDelay: 300 * time.Millisecond,
			Timeout:    2 * time.Second,
			Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		}, server.Endpoint{Server: &http.Server{Handler: mux}, Listener: ln})
	}()

	slow := make(chan int, 1)
	go func() {
		code, _ := status(t.Context(), base+"/slow")
		slow <- code
	}()
	time.Sleep(50 * time.Millisecond)

	stop()
	time.Sleep(50 * time.Millisecond)

	code, err := status(t.Context(), base+"/readyz")
	if err != nil {
		t.Fatalf("server stopped accepting during drain delay: %v", err)
	}
	if code != http.StatusServiceUnavailable {
		t.Errorf("readyz during drain = %d, want 503", code)
	}

	close(release)
	if code := <-slow; code != http.StatusOK {
		t.Errorf("in-flight request = %d, want 200", code)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Serve returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Serve did not return")
	}
}

func TestServeReturnsWhenAServerFails(t *testing.T) {
	ln := listen(t)
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}

	err := server.Serve(context.Background(), server.Shutdown{
		Readiness: server.NewReadiness(),
		Timeout:   time.Second,
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, server.Endpoint{Server: &http.Server{}, Listener: ln})

	if err == nil {
		t.Fatal("expected error from closed listener")
	}
}
