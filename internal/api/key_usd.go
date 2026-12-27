package api

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/thinking"
	usage "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
)

// Store integer ticks (10^-10 USD). Display rounding never changes admission.
const ticksPerDollar = 10_000_000_000
const maxCharge int64 = 1_000_000_000_000_000_000

type dollarBook struct {
	sync.Mutex
	path        string
	spent, held map[string]int64
	blocked     bool
}

var dollars dollarBook

func (b *dollarBook) open(path string) error {
	b.path = path
	b.spent = make(map[string]int64)
	b.held = make(map[string]int64)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return b.save()
	}
	if err != nil {
		return err
	}
	if json.Unmarshal(data, &b.spent) != nil || b.spent == nil {
		return errors.New("invalid USD ledger")
	}
	for _, n := range b.spent {
		if n < 0 || n > maxCharge {
			return errors.New("invalid USD balance")
		}
	}
	return nil
}
func (b *dollarBook) save() error {
	f, err := os.CreateTemp(filepath.Dir(b.path), ".usd-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(b.spent)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), b.path)
	}
	return err
}
func (b *dollarBook) snapshot() (map[string]float64, map[string]float64, bool) {
	b.Lock()
	defer b.Unlock()
	spent, held := map[string]float64{}, map[string]float64{}
	for k, n := range b.spent {
		spent[k] = float64(n) / ticksPerDollar
	}
	for k, n := range b.held {
		held[k] = float64(n) / ticksPerDollar
	}
	return spent, held, b.blocked
}

type usdRate struct {
	Input, Output float64
	Cache, Write  *float64
	Image         *float64 `json:"image_input"`
	ImageCache    *float64 `json:"image_cache"`
	Above         int64
	Tiers         []usdRate
}
type priceFeed struct {
	Updated int64
	Models  map[string]usdRate
}

var prices struct {
	sync.Mutex
	stamp time.Time
	feeds map[string]priceFeed
}

func usdPrice(name string) (usdRate, bool) {
	name = strings.ToLower(strings.TrimSpace(thinking.ParseSuffix(name).ModelName))
	prices.Lock()
	defer prices.Unlock()
	const path = "/var/lib/cpa-pricing/prices.json"
	if info, e := os.Stat(path); e == nil && !info.ModTime().Equal(prices.stamp) && info.Size() <= 8<<20 {
		var feeds map[string]priceFeed
		if raw, e := os.ReadFile(path); e == nil && json.Unmarshal(raw, &feeds) == nil && len(feeds) > 0 {
			prices.feeds = feeds
			prices.stamp = info.ModTime()
		}
	}
	var fallback usdRate
	found := false
	for _, source := range []string{"OpenRouter", "LiteLLM"} {
		feed := prices.feeds[source]
		if rate, ok := feed.Models[name]; ok {
			if time.Now().Unix()-feed.Updated <= 86400 {
				return rate, true
			}
			if !found {
				fallback, found = rate, true
			}
		}
	}
	return fallback, found
}
func orRate(p *float64, def float64) float64 {
	if p != nil {
		return *p
	}
	return def
}
func ticks(usd float64) int64 {
	if usd >= 1e8 || math.IsNaN(usd) {
		return maxCharge
	}
	if usd <= 0 {
		return 0
	}
	return max(1, int64(math.Round(usd*ticksPerDollar)))
}
func (r usdRate) estimate(in, out, cached, write, img, imgCached int64) int64 {
	for _, tier := range r.Tiers {
		if in > tier.Above {
			r.Input, r.Output = tier.Input, tier.Output
			if tier.Cache != nil {
				r.Cache = tier.Cache
			}
			if tier.Write != nil {
				r.Write = tier.Write
			}
		}
	}
	in = max(0, in)
	out = max(0, out)
	cached = min(in, max(0, cached))
	write = min(in-cached, max(0, write))
	plain := in - cached - write
	imgCached = max(0, min(cached, img, imgCached))
	img = max(0, min(plain, img-imgCached))
	read := orRate(r.Cache, r.Input)
	return ticks((float64(plain-img)*r.Input + float64(img)*orRate(r.Image, r.Input) + float64(cached-imgCached)*read + float64(imgCached)*orRate(r.ImageCache, read) + float64(write)*orRate(r.Write, r.Input) + float64(out)*r.Output) / 1e6)
}
func dollarCharge(record usage.Record, fallback usdRate) (int64, bool) {
	d := usage.EnsureTokenBreakdownForProvider(record.Detail, record.Provider, record.ExecutorType)
	if c := d.CostDetails; c != nil {
		if c.Cost != nil && *c.Cost >= 0 && *c.Cost < 1e8 {
			return ticks(*c.Cost), true
		}
		if c.CostInUSDTicks != nil && *c.CostInUSDTicks >= 0 && *c.CostInUSDTicks < maxCharge {
			return *c.CostInUSDTicks, true
		}
	}
	if record.Failed {
		return 0, false
	}
	inp, out, cached, write := d.InputTokens, d.OutputTokens, max(d.CacheReadTokens, d.CachedTokens), d.CacheCreationTokens
	if t := d.TokenBreakdown; t.Quality == "complete" {
		inp, out, cached, write = t.Input.TotalTokens, t.Output.TotalTokens, t.Input.CacheReadTokens, t.Input.CacheWriteTokens
	}
	if inp <= 0 && out <= 0 {
		return 0, false
	}
	if r, ok := usdPrice(record.Model); ok {
		fallback = r
	}
	var image, read int64
	if d.ImageInputTokens != nil {
		image = *d.ImageInputTokens
	}
	if d.CachedImageTokens != nil {
		read = *d.CachedImageTokens
	}
	return fallback.estimate(inp, out, cached, write, image, read), true
}

type spendTicket struct {
	book            *dollarBook
	id              string
	rate            usdRate
	estimate, input int64
	known, done     bool
	fallback        int64
}

func (b *dollarBook) reserve(id string, limit, est, input int64, rate usdRate) (*spendTicket, string) {
	b.Lock()
	defer b.Unlock()
	if b.blocked {
		return nil, "ledger_unavailable"
	}
	if b.spent[id] >= limit {
		return nil, "insufficient_quota"
	}
	if est > limit-b.spent[id]-b.held[id] {
		return nil, "budget_reservation_exceeded"
	}
	b.held[id] += est
	return &spendTicket{book: b, id: id, estimate: est, input: input, rate: rate}, ""
}
func (s *spendTicket) chargeLocked(delta int64) {
	if delta == 0 {
		return
	}
	b := s.book
	b.spent[s.id] = min(maxCharge, max(0, b.spent[s.id]+delta))
	b.blocked = b.save() != nil
}
func (s *spendTicket) report(record usage.Record) {
	n, ok := dollarCharge(record, s.rate)
	if !ok {
		return
	}
	b := s.book
	b.Lock()
	defer b.Unlock()
	s.known = true
	if !s.done {
		release := min(s.estimate, n)
		b.held[s.id] -= release
		s.estimate -= release
	}
	s.chargeLocked(n - s.fallback)
	s.fallback = 0
}
func (s *spendTicket) finish(success bool) {
	b := s.book
	b.Lock()
	defer b.Unlock()
	if s.done {
		return
	}
	s.done = true
	b.held[s.id] -= s.estimate
	if b.held[s.id] == 0 {
		delete(b.held, s.id)
	}
	if !s.known && success {
		s.fallback = s.input
		s.chargeLocked(s.input)
	}
}

func admitUSD(c *gin.Context, p *managedRule) (*spendTicket, bool) {
	path := strings.TrimSuffix(c.Request.URL.Path, "/")
	if p.USD <= 0 || path == "/v1/files" || path == "/v1/messages/count_tokens" {
		return nil, true
	}
	if c.IsWebsocket() {
		failKey(c, 403, "美元限额密钥请使用 HTTP 或 SSE 接口")
		return nil, false
	}
	if c.Request.Method != http.MethodPost {
		return nil, true
	}
	input, output, ok := requestEstimate(c)
	if !ok {
		failKey(c, 400, "无法计算请求费用")
		return nil, false
	}
	model := ""
	if body, ok := c.Request.Body.(*replayBody); ok {
		model = ojson.GetBytes(body.raw, "model").String()
	} else if c.Request.MultipartForm != nil {
		model = c.Request.PostFormValue("model")
	}
	if strings.HasPrefix(path, "/v1beta/models/") {
		model = strings.Split(strings.TrimPrefix(path, "/v1beta/models/"), ":")[0]
	}
	rate, ok := usdPrice(model)
	if !ok {
		failKey(c, 403, "该模型缺少美元单价，限额密钥暂不能调用")
		return nil, false
	}
	est := rate.estimate(input, output, 0, 0, 0, 0)
	ticket, reason := dollars.reserve(p.ID, ticks(p.USD), est, rate.estimate(input, 0, 0, 0, 0, 0), rate)
	if ticket == nil {
		c.Header("Cache-Control", "no-store")
		if reason == "ledger_unavailable" {
			failKey(c, 503, "美元用量暂时无法保存")
			return nil, false
		}
		msg := "该密钥累计美元额度已用尽"
		if reason == "budget_reservation_exceeded" {
			msg = "剩余美元额度不足以预留本次请求，请降低输出上限或等待其他请求完成"
		}
		c.AbortWithStatusJSON(429, gin.H{"error": gin.H{"type": "insufficient_quota", "code": reason, "message": msg}})
		return nil, false
	}
	c.Request = c.Request.WithContext(usage.WithCostObserver(c.Request.Context(), ticket.report))
	return ticket, true
}
