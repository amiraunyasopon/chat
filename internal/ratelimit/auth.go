package ratelimit

import (
	"net"
	"sync"
	"time"
)

const (
	maxAuthAttemptsPerIP = 5
	authLockoutDuration  = 15 * time.Minute
	authEntryTTL         = 15 * time.Minute
	authSweepInterval    = time.Minute
)

type authAttemptEntry struct {
	attempts    int
	lockedUntil time.Time
	lastSeen    time.Time
}

type AuthAttemptLimiter struct {
	mu        sync.Mutex
	entries   map[string]*authAttemptEntry
	lastSweep time.Time
	now       func() time.Time
}

func NewAuthAttemptLimiter() *AuthAttemptLimiter {
	return &AuthAttemptLimiter{
		entries: make(map[string]*authAttemptEntry),
		now:     time.Now,
	}
}

func (l *AuthAttemptLimiter) Allow(rawIP string) bool {
	parsedIP := net.ParseIP(rawIP)
	if parsedIP == nil {
		return false
	}
	ip := parsedIP.String()
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()

	l.sweep(now)

	entry := l.entries[ip]
	if entry != nil {
		if !entry.lockedUntil.IsZero() {
			if now.Before(entry.lockedUntil) {
				return false
			}
			delete(l.entries, ip)
			entry = nil
		} else if now.Sub(entry.lastSeen) >= authEntryTTL {
			delete(l.entries, ip)
			entry = nil
		}
	}

	if entry == nil {
		if len(l.entries) >= maxTrackedIPs {
			return false
		}
		entry = &authAttemptEntry{}
		l.entries[ip] = entry
	}

	entry.attempts++
	entry.lastSeen = now
	if entry.attempts == maxAuthAttemptsPerIP {
		entry.lockedUntil = now.Add(authLockoutDuration)
	}
	return true
}

func (l *AuthAttemptLimiter) Success(rawIP string) {
	parsedIP := net.ParseIP(rawIP)
	if parsedIP == nil {
		return
	}

	l.mu.Lock()
	delete(l.entries, parsedIP.String())
	l.mu.Unlock()
}

func (l *AuthAttemptLimiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < authSweepInterval {
		return
	}
	for ip, entry := range l.entries {
		expired := now.Sub(entry.lastSeen) >= authEntryTTL
		lockoutExpired := !entry.lockedUntil.IsZero() && !now.Before(entry.lockedUntil)
		if expired || lockoutExpired {
			delete(l.entries, ip)
		}
	}
	l.lastSweep = now
}
