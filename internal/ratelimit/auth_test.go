package ratelimit

import (
	"testing"
	"time"
)

func TestAuthAttemptLimiterLocksAfterFiveAndExpires(t *testing.T) {
	now := time.Now()
	limiter := NewAuthAttemptLimiter()
	limiter.now = func() time.Time { return now }

	for attempt := 1; attempt <= maxAuthAttemptsPerIP; attempt++ {
		if !limiter.Allow("192.0.2.10") {
			t.Fatalf("attempt %d was unexpectedly blocked", attempt)
		}
	}
	if limiter.Allow("192.0.2.10") {
		t.Fatal("attempt after the five-attempt limit was allowed")
	}

	now = now.Add(authLockoutDuration)
	if !limiter.Allow("192.0.2.10") {
		t.Fatal("attempt was not allowed after the lockout expired")
	}
}

func TestAuthAttemptLimiterSharesAttemptsAndResetsOnSuccess(t *testing.T) {
	limiter := NewAuthAttemptLimiter()
	ip := "192.0.2.11"

	for attempt := 1; attempt < maxAuthAttemptsPerIP; attempt++ {
		if !limiter.Allow(ip) {
			t.Fatalf("attempt %d was unexpectedly blocked", attempt)
		}
	}
	limiter.Success(ip)

	for attempt := 1; attempt <= maxAuthAttemptsPerIP; attempt++ {
		if !limiter.Allow(ip) {
			t.Fatalf("attempt %d after success was unexpectedly blocked", attempt)
		}
	}
	if limiter.Allow(ip) {
		t.Fatal("attempt after the reset limit was allowed")
	}
}

func TestAuthAttemptLimiterKeepsAddressesIndependent(t *testing.T) {
	limiter := NewAuthAttemptLimiter()
	for attempt := 1; attempt <= maxAuthAttemptsPerIP; attempt++ {
		if !limiter.Allow("192.0.2.12") {
			t.Fatalf("attempt %d for first IP was unexpectedly blocked", attempt)
		}
	}
	if limiter.Allow("192.0.2.12") {
		t.Fatal("first IP should be locked")
	}
	if !limiter.Allow("192.0.2.13") {
		t.Fatal("a different IP was blocked")
	}
}
