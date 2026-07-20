package idempotency

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestExecute_NoKeyBypassesCache(t *testing.T) {
	s := New(time.Hour)
	defer s.Close()

	var calls int32
	fn := func() *CachedResponse {
		atomic.AddInt32(&calls, 1)
		return &CachedResponse{StatusCode: 200, Body: []byte("ok")}
	}

	for i := 0; i < 3; i++ {
		resp, replayed, err := s.Execute(context.Background(), "", fn)
		if err != nil {
			t.Fatalf("Execute() error = %v", err)
		}
		if replayed {
			t.Errorf("Execute() with empty key should never replay")
		}
		if resp.StatusCode != 200 {
			t.Errorf("StatusCode = %d, want 200", resp.StatusCode)
		}
	}
	if got := atomic.LoadInt32(&calls); got != 3 {
		t.Errorf("fn called %d times, want 3", got)
	}
}

func TestExecute_CacheableResultIsReplayed(t *testing.T) {
	s := New(time.Hour)
	defer s.Close()

	var calls int32
	fn := func() *CachedResponse {
		atomic.AddInt32(&calls, 1)
		return &CachedResponse{StatusCode: 200, Body: []byte("sent")}
	}

	resp1, replayed1, err := s.Execute(context.Background(), "key-1", fn)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if replayed1 {
		t.Errorf("first call: replayed = true, want false")
	}

	resp2, replayed2, err := s.Execute(context.Background(), "key-1", fn)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !replayed2 {
		t.Errorf("second call: replayed = false, want true")
	}
	if string(resp2.Body) != string(resp1.Body) {
		t.Errorf("replayed body = %q, want %q", resp2.Body, resp1.Body)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Errorf("fn called %d times, want 1 (should not re-send)", got)
	}
}

func TestExecute_NonCacheableResultIsNotReplayed(t *testing.T) {
	s := New(time.Hour)
	defer s.Close()

	var calls int32
	fn := func() *CachedResponse {
		atomic.AddInt32(&calls, 1)
		return &CachedResponse{StatusCode: 502, Body: []byte("upstream failed")}
	}

	_, replayed1, _ := s.Execute(context.Background(), "key-2", fn)
	if replayed1 {
		t.Errorf("first call: replayed = true, want false")
	}
	_, replayed2, _ := s.Execute(context.Background(), "key-2", fn)
	if replayed2 {
		t.Errorf("second call: replayed = true, want false (502 must not be cached, retry should re-send)")
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Errorf("fn called %d times, want 2 (transient failure must allow retry)", got)
	}
}

func TestExecute_ConcurrentDuplicateKeyOnlySendsOnce(t *testing.T) {
	s := New(time.Hour)
	defer s.Close()

	var calls int32
	release := make(chan struct{})
	fn := func() *CachedResponse {
		atomic.AddInt32(&calls, 1)
		<-release // hold until every concurrent caller has arrived, to force overlap
		return &CachedResponse{StatusCode: 200, Body: []byte("sent-once")}
	}

	const n = 10
	var wg sync.WaitGroup
	results := make([]*CachedResponse, n)
	replays := make([]bool, n)
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			resp, replayed, err := s.Execute(context.Background(), "concurrent-key", fn)
			if err != nil {
				t.Errorf("Execute() error = %v", err)
				return
			}
			results[i] = resp
			replays[i] = replayed
		}(i)
	}

	time.Sleep(50 * time.Millisecond) // let all goroutines pile up as waiters
	close(release)
	wg.Wait()

	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("fn called %d times, want exactly 1 for %d concurrent identical keys", got, n)
	}
	for i, resp := range results {
		if resp == nil || string(resp.Body) != "sent-once" {
			t.Errorf("result[%d] = %v, want body 'sent-once'", i, resp)
		}
	}
}

func TestExecute_ExpiredEntryIsNotReplayed(t *testing.T) {
	s := New(time.Minute)
	defer s.Close()
	fakeNow := time.Now()
	s.now = func() time.Time { return fakeNow }

	var calls int32
	fn := func() *CachedResponse {
		atomic.AddInt32(&calls, 1)
		return &CachedResponse{StatusCode: 200, Body: []byte("ok")}
	}

	s.Execute(context.Background(), "key-3", fn)
	fakeNow = fakeNow.Add(2 * time.Minute) // advance past TTL
	_, replayed, _ := s.Execute(context.Background(), "key-3", fn)
	if replayed {
		t.Errorf("replayed = true after TTL expiry, want false")
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Errorf("fn called %d times, want 2 (expired entry should re-send)", got)
	}
}

func TestExecute_ContextCancelledWhileWaiting(t *testing.T) {
	s := New(time.Hour)
	defer s.Close()

	release := make(chan struct{})
	ownerStarted := make(chan struct{})
	fn := func() *CachedResponse {
		close(ownerStarted)
		<-release
		return &CachedResponse{StatusCode: 200, Body: []byte("ok")}
	}

	go s.Execute(context.Background(), "key-4", fn)
	<-ownerStarted

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, _, err := s.Execute(ctx, "key-4", func() *CachedResponse {
		t.Fatal("waiter should not become owner while original owner is in-flight")
		return nil
	})
	if err == nil {
		t.Errorf("Execute() error = nil, want context deadline error")
	}
	close(release)
}

func TestReap_RemovesExpiredEntries(t *testing.T) {
	s := New(time.Minute)
	defer s.Close()
	fakeNow := time.Now()
	s.now = func() time.Time { return fakeNow }

	s.Execute(context.Background(), "expiring-key", func() *CachedResponse {
		return &CachedResponse{StatusCode: 200, Body: []byte("ok")}
	})

	fakeNow = fakeNow.Add(2 * time.Minute)
	s.reap()

	s.mu.Lock()
	_, exists := s.entries["expiring-key"]
	s.mu.Unlock()
	if exists {
		t.Errorf("entry still present after reap() past TTL")
	}
}
