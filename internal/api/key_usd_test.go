package api

import (
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	"path/filepath"
	"sync"
	"testing"
)

func TestUSDBudget(t *testing.T) {
	var b dollarBook
	file := filepath.Join(t.TempDir(), "spent.json")
	if err := b.open(file); err != nil {
		t.Fatal(err)
	}
	rate := usdRate{Input: 2, Output: 10, Cache: usage.Float64Ptr(.5)}
	if rate.estimate(400, 100, 200, 0, 0, 0) != ticks(.0015) {
		t.Fatal("estimate")
	}
	var wg sync.WaitGroup
	tickets := make(chan *spendTicket, 32)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, _ := b.reserve("a", 100, 10, 1, rate)
			if s != nil {
				tickets <- s
			}
		}()
	}
	wg.Wait()
	close(tickets)
	if len(tickets) != 10 {
		t.Fatal(len(tickets))
	}
	for s := range tickets {
		s.finish(false)
	}
	x, _ := b.reserve("a", 100, 50, 10, rate)
	x.finish(true)
	if b.spent["a"] != 10 {
		t.Fatal(b.spent)
	}
	report := func(n int64) usage.Record {
		return usage.Record{Detail: usage.Detail{CostDetails: &usage.CostDetails{CostInUSDTicks: &n}}}
	}
	x.report(report(0))
	if b.spent["a"] != 0 {
		t.Fatal("zero reported cost")
	}
	x.report(report(70))
	x.report(report(30))
	var restart dollarBook
	if err := restart.open(file); err != nil {
		t.Fatal(err)
	}
	if _, reason := restart.reserve("a", 100, 1, 1, rate); reason != "insufficient_quota" {
		t.Fatal("quota after restart")
	}
	y, reason := restart.reserve("b", 100, 50, 10, rate)
	if reason != "" {
		t.Fatal(reason)
	}
	y.report(report(35))
	y.finish(true)
	y.finish(true)
	if restart.spent["b"] != 35 || restart.held["b"] != 0 {
		t.Fatal("incorrect charge")
	}
	if _, reason := restart.reserve("b", 100, 66, 1, rate); reason != "budget_reservation_exceeded" {
		t.Fatal(reason)
	}
}
