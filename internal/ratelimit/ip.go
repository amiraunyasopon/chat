package ratelimit

import (
	"net"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	entryTTL      = 10 * time.Minute
	sweepInterval = time.Minute
	maxTrackedIPs = 10_000
)

type ipEntry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

type IPLimiter struct {
	mu        sync.Mutex
	entries   map[string]*ipEntry
	lastSweep time.Time
	limit     rate.Limit
	burst     int
}

func NewIPLimiter(limit rate.Limit, burst int) *IPLimiter {
	return &IPLimiter{
		entries: make(map[string]*ipEntry),
		limit:   limit,
		burst:   burst,
	}
}

func (l *IPLimiter) Allow(rawIP string) bool {
	parsedIP := net.ParseIP(rawIP)
	if parsedIP == nil {
		return false
	}
	ip := parsedIP.String()
	now := time.Now()

	l.mu.Lock()
	defer l.mu.Unlock()

	if now.Sub(l.lastSweep) >= sweepInterval {
		for key, entry := range l.entries {
			if now.Sub(entry.lastSeen) >= entryTTL {
				delete(l.entries, key)
			}
		}
		l.lastSweep = now
	}

	entry := l.entries[ip]
	if entry == nil {
		if len(l.entries) >= maxTrackedIPs {
			return false
		}
		entry = &ipEntry{limiter: rate.NewLimiter(l.limit, l.burst)}
		l.entries[ip] = entry
	}

	entry.lastSeen = now
	return entry.limiter.Allow()
}
