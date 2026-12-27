package api

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/keyscope"
)

// Keep ingress-only settings separate from the rule propagated to executors.
type managedRule struct {
	keyscope.Rule
	RPM int
	USD float64
}

const maxKeyRPM = 1000000

// requestWindows stores only the hashed key ID and admission timestamps.
// The lock protects the complete expire-check-admit operation.
type requestWindows struct {
	mu        sync.Mutex
	now       func() time.Time
	entries   map[string][]time.Time
	nextSweep time.Time
}

var keyRPM = requestWindows{now: time.Now}

func (l *requestWindows) active(id string, now time.Time) []time.Time {
	q := l.entries[id]
	cutoff := now.Add(-time.Minute)
	for len(q) > 0 && !q[0].After(cutoff) {
		q = q[1:]
	}
	if len(q) == 0 {
		delete(l.entries, id)
		return nil
	}
	l.entries[id] = q
	return q
}

func (l *requestWindows) count(id string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.active(id, l.now()))
}

func (l *requestWindows) admit(id string, limit int) (int, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if l.entries == nil {
		l.entries = make(map[string][]time.Time)
	}
	if !now.Before(l.nextSweep) {
		for k := range l.entries {
			l.active(k, now)
		}
		l.nextSweep = now.Add(time.Minute)
	}
	q := l.active(id, now)
	if len(q) >= limit {
		// If a limit was lowered, wait until enough prior requests expire.
		wait := q[len(q)-limit].Add(time.Minute).Sub(now)
		return 0, int((wait + time.Second - 1) / time.Second)
	}
	l.entries[id] = append(q, now)
	return limit - len(q) - 1, 0
}

func (l *requestWindows) allow(c *gin.Context, rule *managedRule) bool {
	if rule.RPM <= 0 {
		return true
	}
	path := strings.TrimSuffix(c.Request.URL.Path, "/")
	if path == "/v1/files" || path == "/v1/messages/count_tokens" {
		return true
	}
	if c.Request.Method != http.MethodPost && !c.IsWebsocket() {
		return true
	}
	remaining, retry := l.admit(rule.ID, rule.RPM)
	c.Header("X-RateLimit-Limit-Requests", strconv.Itoa(rule.RPM))
	c.Header("X-RateLimit-Remaining-Requests", strconv.Itoa(remaining))
	if retry == 0 {
		return true
	}
	c.Header("Retry-After", strconv.Itoa(retry))
	c.Header("Cache-Control", "no-store")
	c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": gin.H{
		"type": "rate_limit_error", "code": "rate_limit_exceeded",
		"message": "该 API 密钥已达到每分钟请求上限，请在 " + strconv.Itoa(retry) + " 秒后重试。",
		"limit":   rule.RPM, "retry_after": retry,
	}})
	return false
}
