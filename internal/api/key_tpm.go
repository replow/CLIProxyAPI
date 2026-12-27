package api

import (
	"bytes"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/keyscope"
	"github.com/tiktoken-go/tokenizer"
)

var tokenCodec = sync.OnceValues(func() (tokenizer.Codec, error) {
	return tokenizer.Get(tokenizer.O200kBase)
})

// Bound the work per tokenizer call, including inputs containing long runs
// of identical characters. Large binary media are estimated separately.
func countText(s string) int64 {
	enc, err := tokenCodec()
	if err != nil {
		return int64(len(s))
	}
	var n int64
	for len(s) > 0 {
		end := min(len(s), 2048)
		for end < len(s) && end > 0 && !utf8.RuneStart(s[end]) {
			end--
		}
		if end == 0 {
			return n + int64(len(s))
		}
		k, e := enc.Count(s[:end])
		if e != nil {
			return n + int64(len(s))
		}
		n += int64(k)
		s = s[end:]
	}
	return n
}

func estimatePart(x ojson.Result, depth int) int64 {
	if depth > 48 {
		return int64(len(x.Raw))
	}
	if x.Type == ojson.String {
		return countText(x.String())
	}
	if x.Type != ojson.JSON {
		return 1
	}
	if x.IsObject() {
		switch x.Get("type").String() {
		case "image_url", "image", "input_image", "input_file", "input_audio", "input_video_reference", "video_url":
			return 256
		}
	}
	var n int64
	x.ForEach(func(k, v ojson.Result) bool {
		if k.String() == "inlineData" || k.String() == "inline_data" {
			n += 256
			return true
		}
		n += estimatePart(v, depth+1)
		if k.String() == "role" {
			n += 3
		}
		return true
	})
	return n
}

func estimateRequest(b []byte) (int64, int64) {
	root := ojson.ParseBytes(b)
	var input, output int64
	for _, name := range []string{"messages", "input", "prompt", "instructions", "system", "tools", "functions", "contents", "systemInstruction", "response_format", "documents", "query", "instances"} {
		if part := root.Get(name); part.Exists() {
			input += estimatePart(part, 0)
		}
	}
	for _, name := range []string{"max_tokens", "max_completion_tokens", "max_output_tokens", "generationConfig.maxOutputTokens", "generation_config.max_output_tokens"} {
		cap := root.Get(name)
		if cap.Type == ojson.Number && cap.Float() > 0 {
			if cap.Float() > float64(keyscope.MaxTPM) {
				output = keyscope.MaxTPM + 1
				break
			}
			output = max(output, cap.Int())
		}
	}
	if n := root.Get("n").Int(); n > 1 && output > 0 {
		output *= min(n, keyscope.MaxTPM)
	}
	return max(input, 1), output
}

// A body already validated by authorizeKey need not be allocated twice.
type replayBody struct {
	*bytes.Reader
	raw []byte
}

func (*replayBody) Close() error { return nil }

func requestEstimate(c *gin.Context) (int64, int64, bool) {
	if m, ok := c.Get("keyRequestEstimate"); ok {
		n := m.([2]int64)
		return n[0], n[1], true
	}
	req := c.Request
	if strings.HasPrefix(c.ContentType(), "multipart/") {
		if req.MultipartForm == nil && req.ParseMultipartForm(8<<20) != nil {
			return 0, 0, false
		}
		n := countText(req.FormValue("prompt"))
		for _, files := range req.MultipartForm.File {
			n += int64(len(files)) * 256
		}
		return max(n, 1), 0, true
	}
	var b []byte
	if body, ok := req.Body.(*replayBody); ok {
		b = body.raw
	} else {
		var err error
		b, err = io.ReadAll(http.MaxBytesReader(c.Writer, req.Body, 64<<20))
		_ = req.Body.Close()
		if err != nil || !ojson.ValidBytes(b) {
			return 0, 0, false
		}
		req.Body = &replayBody{Reader: bytes.NewReader(b), raw: b}
	}
	in, out := estimateRequest(b)
	c.Set("keyRequestEstimate", [2]int64{in, out})
	return in, out, true
}

func admitTokens(c *gin.Context, p *managedRule) (int64, bool) {
	path := strings.TrimSuffix(c.Request.URL.Path, "/")
	if p.TPM <= 0 || path == "/v1/files" || path == "/v1/messages/count_tokens" {
		return 0, true
	}
	if c.IsWebsocket() {
		failKey(c, 403, "TPM 限额密钥请使用 HTTP 或 SSE 接口")
		return 0, false
	}
	if c.Request.Method != http.MethodPost {
		return 0, true
	}
	input, output, ok := requestEstimate(c)
	if !ok {
		failKey(c, 400, "无法读取用于 TPM 计量的请求内容")
		return 0, false
	}
	ticket, left, wait := keyscope.Tokens.Reserve(p.ID, p.TPM, input+output)
	c.Header("X-RateLimit-Limit-Tokens", strconv.FormatInt(p.TPM, 10))
	c.Header("X-RateLimit-Remaining-Tokens", strconv.FormatInt(left, 10))
	if ticket == nil {
		c.Header("Cache-Control", "no-store")
		msg := "单次请求超过 TPM 上限，请缩短输入或降低最大输出 Token 数。"
		if wait > 0 {
			c.Header("Retry-After", strconv.FormatInt(wait, 10))
			msg = "该密钥的 TPM 额度暂时不足，请稍后重试。"
		}
		c.AbortWithStatusJSON(429, gin.H{"error": gin.H{"type": "rate_limit_error", "code": "tpm_limit_exceeded", "message": msg, "limit": p.TPM, "remaining": left, "requested": input + output, "retry_after": wait}})
		return 0, false
	}
	p.Budget = ticket
	c.Request = c.Request.WithContext(keyscope.With(c.Request.Context(), &p.Rule))
	return input, true
}
