package ratelimit

import (
	"sync"
	"time"
)

const sweepEvery = time.Minute

type entry struct {
	count   int64
	expires time.Time
}

type memory struct {
	mu      sync.Mutex
	counts  map[string]entry
	sweepAt time.Time
}

func newMemory() *memory {
	return &memory{counts: map[string]entry{}}
}

func (m *memory) incr(key string, expires, now time.Time) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !now.Before(m.sweepAt) {
		m.sweep(now)
	}
	e := m.counts[key]
	e.count++
	e.expires = expires
	m.counts[key] = e
	return e.count
}

func (m *memory) sweep(now time.Time) {
	for k, e := range m.counts {
		if !now.Before(e.expires) {
			delete(m.counts, k)
		}
	}
	m.sweepAt = now.Add(sweepEvery)
}
