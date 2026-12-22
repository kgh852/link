package server

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"
)

type Endpoint struct {
	Server   *http.Server
	Listener net.Listener
}

type Shutdown struct {
	Readiness  *Readiness
	DrainDelay time.Duration
	Timeout    time.Duration
	Logger     *slog.Logger
}

func Serve(ctx context.Context, shutdown Shutdown, endpoints ...Endpoint) error {
	failed := make(chan error, len(endpoints))
	for _, e := range endpoints {
		go func() {
			if err := e.Server.Serve(e.Listener); !errors.Is(err, http.ErrServerClosed) {
				failed <- err
			}
		}()
	}

	var cause error
	select {
	case <-ctx.Done():
		shutdown.Logger.Info("shutdown started", "drain_delay", shutdown.DrainDelay.String())
		shutdown.Readiness.Drain()
		time.Sleep(shutdown.DrainDelay)
	case cause = <-failed:
		shutdown.Logger.Error("server failed", "error", cause)
	}

	return errors.Join(cause, stopAll(shutdown.Timeout, endpoints))
}

func stopAll(timeout time.Duration, endpoints []Endpoint) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	errs := make([]error, len(endpoints))
	for i, e := range endpoints {
		errs[i] = e.Server.Shutdown(ctx)
	}
	return errors.Join(errs...)
}
