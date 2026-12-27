package api

import (
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
)

func TestRPMSlidingAndChange(t *testing.T) {
	now := time.Unix(120, 0)
	l := requestWindows{now: func() time.Time { return now }}
	if n, wait := l.admit("one", 2); n != 1 || wait != 0 {
		t.Fatal(n, wait)
	}
	now = now.Add(30 * time.Second)
	l.admit("one", 2)
	if _, wait := l.admit("one", 2); wait != 30 {
		t.Fatal(wait)
	}
	if _, wait := l.admit("one", 1); wait != 60 {
		t.Fatal(wait)
	}
	if _, wait := l.admit("two", 1); wait != 0 {
		t.Fatal(wait)
	}
	now = now.Add(30 * time.Second)
	if n, wait := l.admit("one", 2); wait != 0 || n != 0 {
		t.Fatal(n, wait)
	}
	if l.count("two") != 1 {
		t.Fatal("unexpected reset")
	}
	now = now.Add(60 * time.Second)
	if l.count("one")+l.count("two") != 0 {
		t.Fatal("expired requests retained")
	}
}

func TestRPMConcurrent(t *testing.T) {
	l := requestWindows{now: func() time.Time { return time.Unix(100, 0) }}
	var wg sync.WaitGroup
	var admitted atomic.Int32
	for range 128 {
		wg.Go(func() {
			if _, wait := l.admit("key", 10); wait == 0 {
				admitted.Add(1)
			}
		})
	}
	wg.Wait()
	if admitted.Load() != 10 {
		t.Fatalf("got %d", admitted.Load())
	}
}

func TestRPMHTTP(t *testing.T) {
	var r managedRule
	if err := json.Unmarshal([]byte(`{"Name":"legacy","Enabled":true,"ID":"a","Mode":"deny"}`), &r); err != nil || r.RPM != 0 || r.ID != "a" || !r.Enabled {
		t.Fatalf("migration: %+v", r)
	}
	l := requestWindows{now: func() time.Time { return time.Unix(100, 0) }}
	req := func(method, path string, want int) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(method, path, nil)
		ok := l.allow(c, &r)
		if ok != (want == 200) || w.Code != want {
			t.Fatalf("%s %s: %d", method, path, w.Code)
		}
		if want == 429 && (w.Header().Get("Retry-After") != "60" || w.Header().Get("X-RateLimit-Remaining-Requests") != "0" || !c.IsAborted()) {
			t.Fatal(w.Header())
		}
	}
	req("POST", "/v1/responses", 200)
	r.RPM = 1
	req("GET", "/v1/models", 200)
	req("POST", "/v1/files", 200)
	req("POST", "/v1/messages/count_tokens", 200)
	req("POST", "/v1/chat/completions", 200)
	req("POST", "/v1/responses", 429)
	req("GET", "/v1/models", 200)
	r.RPM = 0
	req("POST", "/v1/responses", 200)
}
