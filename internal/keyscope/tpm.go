package keyscope

import (
	"sync"
	"time"
)

const MaxTPM int64 = 1_000_000_000

// Separate live reservations from settled charges. A stream may last
// longer than a minute and must still hold its reservation until delivery.
type tokenCharge struct {
	at time.Time
	n  int64
}
type tokenWindow struct {
	pending, used int64
	charges       []*tokenCharge
}
type Limiter struct {
	mu        sync.Mutex
	keys      map[string]*tokenWindow
	nextSweep time.Time
	now       func() time.Time
}
type Reservation struct {
	limiter            *Limiter
	key                string
	estimate, reported int64
	done               bool
	charge             *tokenCharge
}

var Tokens = &Limiter{now: time.Now}

func (w *tokenWindow) expire(now time.Time) {
	for len(w.charges) > 0 && now.Sub(w.charges[0].at) >= time.Minute {
		w.used -= w.charges[0].n
		w.charges[0] = nil
		w.charges = w.charges[1:]
	}
	if len(w.charges) == 0 {
		w.charges = nil
	}
}

func (l *Limiter) window(id string, now time.Time) *tokenWindow {
	if l.keys == nil {
		l.keys = make(map[string]*tokenWindow)
	}
	if !now.Before(l.nextSweep) {
		for k, w := range l.keys {
			w.expire(now)
			if w.pending == 0 && w.used == 0 {
				delete(l.keys, k)
			}
		}
		l.nextSweep = now.Add(time.Minute)
	}
	w := l.keys[id]
	if w == nil {
		w = new(tokenWindow)
		l.keys[id] = w
	}
	w.expire(now)
	return w
}

func (l *Limiter) Snapshot(id string) (int64, int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.window(id, l.now())
	return w.used, w.pending
}

// Reserve atomically tests and debits the estimated total. A zero delay
// with no reservation means the request alone exceeds the configured limit.
func (l *Limiter) Reserve(id string, limit, estimate int64) (*Reservation, int64, int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	w := l.window(id, now)
	left := limit - w.pending - w.used
	estimate = max(estimate, 1)
	if estimate > left {
		leftNow := max(int64(0), left)
		if estimate > limit {
			return nil, leftNow, 0
		}
		for _, c := range w.charges {
			left += c.n
			if left >= estimate {
				d := c.at.Add(time.Minute).Sub(now)
				return nil, leftNow, int64((d + time.Second - 1) / time.Second)
			}
		}
		return nil, leftNow, 1
	}
	w.pending += estimate
	return &Reservation{limiter: l, key: id, estimate: estimate}, left - estimate, 0
}

// Report accounts for each provider execution, including video turns.
// Late publications replace a fallback estimate instead of adding to it.
func (r *Reservation) Report(n int64) {
	if r == nil || n <= 0 {
		return
	}
	l := r.limiter
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	w := l.window(r.key, now)
	before := max(r.estimate, r.reported)
	r.reported = min(2*MaxTPM, r.reported+min(n, 2*MaxTPM))
	if !r.done {
		w.pending += max(r.estimate, r.reported) - before
		return
	}
	r.settle(w, now, r.reported)
}

func (r *Reservation) settle(w *tokenWindow, now time.Time, n int64) {
	if n <= 0 {
		return
	}
	if r.charge != nil {
		if now.Sub(r.charge.at) >= time.Minute {
			return
		}
		w.used += n - r.charge.n
		r.charge.n = n
		return
	}
	r.charge = &tokenCharge{at: now, n: n}
	w.charges = append(w.charges, r.charge)
	w.used += n
}

func (r *Reservation) Finish(fallback int64) {
	if r == nil {
		return
	}
	l := r.limiter
	l.mu.Lock()
	defer l.mu.Unlock()
	if r.done {
		return
	}
	r.done = true
	now := l.now()
	w := l.window(r.key, now)
	w.pending -= max(r.estimate, r.reported)
	n := r.reported
	if fallback > 0 && n == 0 {
		n = min(fallback, r.estimate)
	}
	r.settle(w, now, n)
}
