package ratelimit

import "testing"

func TestLimiter_DisabledWhenRPSZero(t *testing.T) {
	l := New(0, 0)
	for i := 0; i < 100; i++ {
		if !l.Allow() {
			t.Fatalf("Allow() = false with RPS=0 (disabled), want always true")
		}
	}
}

func TestLimiter_BurstThenDeny(t *testing.T) {
	l := New(1, 2)
	if !l.Allow() {
		t.Fatalf("Allow() #1 = false, want true (within burst)")
	}
	if !l.Allow() {
		t.Fatalf("Allow() #2 = false, want true (within burst)")
	}
	if l.Allow() {
		t.Fatalf("Allow() #3 = true, want false (burst exhausted)")
	}
}
