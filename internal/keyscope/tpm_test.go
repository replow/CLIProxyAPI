package keyscope

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTPMWindow(t *testing.T) {
	now := time.Unix(1234, 0)
	l := Limiter{now: func() time.Time { return now }}
	a, left, _ := l.Reserve("a", 100, 60)
	if left != 40 {
		t.Fatal(left)
	}
	if b, _, wait := l.Reserve("a", 100, 41); b != nil || wait != 1 {
		t.Fatal("oversold pending")
	}
	if _, _, wait := l.Reserve("a", 100, 101); wait != 0 {
		t.Fatal("permanent oversize")
	}
	now = now.Add(70 * time.Second)
	if u, p := l.Snapshot("a"); u != 0 || p != 60 {
		t.Fatal(u, p)
	}
	a.Report(13)
	a.Report(7)
	a.Finish(60)
	a.Finish(60)
	if u, p := l.Snapshot("a"); u != 20 || p != 0 {
		t.Fatal(u, p)
	}
	b, _, _ := l.Reserve("a", 100, 70)
	b.Finish(0)
	if u, p := l.Snapshot("a"); u != 20 || p != 0 {
		t.Fatal(u, p)
	}
	now = now.Add(59 * time.Second)
	if r, _, wait := l.Reserve("a", 100, 81); r != nil || wait != 1 {
		t.Fatal(wait)
	}
	now = now.Add(time.Second)
	if u, p := l.Snapshot("a"); u+p != 0 {
		t.Fatal(u, p)
	}
	c, _, _ := l.Reserve("b", 100, 50)
	c.Finish(22)
	if u, _ := l.Snapshot("b"); u != 22 {
		t.Fatal(u)
	}
	c.Report(11)
	c.Report(8)
	if u, _ := l.Snapshot("b"); u != 19 {
		t.Fatal(u)
	}
	d, _, _ := l.Reserve("b", 100, 50)
	d.Report(120)
	d.Finish(0)
	if u, _ := l.Snapshot("b"); u != 139 {
		t.Fatal(u)
	}
	if u, p := l.Snapshot("a"); u+p != 0 {
		t.Fatal("key isolation")
	}
}
func TestTPMParallel(t *testing.T) {
	l := Limiter{now: func() time.Time { return time.Unix(100, 0) }}
	var wg sync.WaitGroup
	var success atomic.Int32
	for range 128 {
		wg.Go(func() {
			if a, _, _ := l.Reserve("k", 100, 10); a != nil {
				success.Add(1)
				a.Report(10)
				a.Finish(1)
			}
		})
	}
	wg.Wait()
	if success.Load() != 10 {
		t.Fatal(success.Load())
	}
	if u, p := l.Snapshot("k"); u != 100 || p != 0 {
		t.Fatal(u, p)
	}
}
