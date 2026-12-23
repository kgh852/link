package ratelimit

func MemoryEntries(l *Limiter) int {
	l.memory.mu.Lock()
	defer l.memory.mu.Unlock()
	return len(l.memory.counts)
}
