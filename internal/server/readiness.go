package server

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
)

const checkTimeout = 2 * time.Second

var errDraining = errors.New("draining")

type Check func(context.Context) error

type Readiness struct {
	draining atomic.Bool
	checks   []Check
}

func NewReadiness(checks ...Check) *Readiness {
	return &Readiness{checks: checks}
}

func (r *Readiness) Drain() {
	r.draining.Store(true)
}

func (r *Readiness) Ready(ctx context.Context) error {
	if r.draining.Load() {
		return errDraining
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	for _, check := range r.checks {
		if err := check(ctx); err != nil {
			return err
		}
	}
	return nil
}
