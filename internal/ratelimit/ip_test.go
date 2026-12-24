package ratelimit

import (
	"testing"

	"golang.org/x/time/rate"
)

func TestIPLimiterAllowsBurstThenRejects(t *testing.T) {
	limiter := NewIPLimiter(rate.Limit(0), 2)

	for i := 0; i < 2; i++ {
		if !limiter.Allow("192.0.2.1") {
			t.Fatalf("Allow() rejected burst attempt %d", i+1)
		}
	}
	if limiter.Allow("192.0.2.1") {
		t.Fatal("Allow() accepted an attempt after the burst was exhausted")
	}
}

func TestIPLimiterTracksAddressesSeparately(t *testing.T) {
	limiter := NewIPLimiter(rate.Limit(0), 1)

	if !limiter.Allow("192.0.2.1") {
		t.Fatal("Allow() rejected the first address")
	}
	if limiter.Allow("192.0.2.1") {
		t.Fatal("Allow() accepted an exhausted address")
	}
	if !limiter.Allow("192.0.2.2") {
		t.Fatal("Allow() did not provide a separate burst to another address")
	}
}

func TestIPLimiterRejectsInvalidAddresses(t *testing.T) {
	limiter := NewIPLimiter(rate.Limit(1), 1)

	for _, ip := range []string{"", "localhost", "not-an-ip", "192.0.2.999"} {
		if limiter.Allow(ip) {
			t.Errorf("Allow(%q) accepted an invalid IP address", ip)
		}
	}
}
