package api

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/keyscope"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/thinking"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v8/sdk/access"
	"io"
	"math"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
)

var keyDB = struct {
	sync.RWMutex
	rules  map[string]managedRule
	server *Server
	path   string
}{}

func (s *Server) initKeys() {
	path := os.Getenv("CPA_RULES_FILE")
	if path == "" {
		return
	}
	b, e := os.ReadFile(path)
	var rules map[string]managedRule
	if e != nil || json.Unmarshal(b, &rules) != nil || rules == nil {
		panic("cannot load key rules")
	}
	if dollars.open(path+".usd.json") != nil {
		dollars.blocked = true
	}
	keyDB.server = s
	keyDB.path = path
	keyDB.rules = rules
}
func legacyRule(k string) managedRule {
	hint := "••••"
	if len(k) > 9 {
		hint += k[len(k)-5:]
	}
	return managedRule{Rule: keyscope.Rule{ID: keyscope.Hash(k), Legacy: true, Hint: hint, Name: "原有密钥 " + hint, Enabled: true, Mode: "deny"}}
}
func allKeys() map[string]managedRule {
	out := map[string]managedRule{}
	for _, k := range keyDB.server.getConfig().APIKeys {
		r := legacyRule(k)
		out[r.ID] = r
	}
	for id, r := range keyDB.rules {
		if _, ok := out[id]; ok || !r.Legacy {
			out[id] = r
		}
	}
	return out
}

type keyAccount struct {
	ID, Provider, Label string
	Disabled            bool
	Models              []string
}

func accounts(r *keyscope.Rule) []keyAccount {
	out := []keyAccount{}
	for _, a := range keyDB.server.handlers.AuthManager.List() {
		if a == nil || !r.Account(a.Provider, a.ID) {
			continue
		}
		id := keyscope.AccountID(a.Provider, a.ID)
		kind, label := a.AccountInfo()
		if kind != "oauth" || label == "" {
			label = a.Provider + " · " + id[:7]
		}
		row := keyAccount{id, a.Provider, label, a.Disabled, []string{}}
		for _, m := range registry.GetGlobalRegistry().GetModelsForClient(a.ID) {
			if m != nil && r.Model(m.ID) {
				row.Models = append(row.Models, m.ID)
			}
		}
		sort.Strings(row.Models)
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Provider+out[i].Label < out[j].Provider+out[j].Label })
	return out
}
func failKey(c *gin.Context, status int, msg string) {
	c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"message": msg, "type": "key_policy"}})
}
func keyAdmin(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	if keyDB.server == nil {
		c.AbortWithStatus(503)
		return
	}
	keyDB.Lock()
	defer keyDB.Unlock()
	rows := allKeys()
	if c.Request.Method == "GET" {
		refs := map[string]string{}
		if base := c.Query("nameBase"); base != "" && len(base) <= 2048 {
			for _, k := range keyDB.server.getConfig().APIKeys {
				var buf bytes.Buffer
				enc := json.NewEncoder(&buf)
				enc.SetEscapeHTML(false)
				if enc.Encode([]string{"api-key-name", base, k}) == nil {
					refs[keyscope.Hash(k)] = keyscope.Hash(strings.TrimSuffix(buf.String(), "\n"))
				}
			}
		}
		tpmUsed, tpmPending := map[string]int64{}, map[string]int64{}
		used := make(map[string]int)
		for id, rule := range rows {
			if rule.TPM > 0 {
				tpmUsed[id], tpmPending[id] = keyscope.Tokens.Snapshot(id)
			}
			if rule.RPM > 0 {
				used[id] = keyRPM.count(id)
			}
		}
		spent, reserved, blocked := dollars.snapshot()
		for id := range spent {
			if _, ok := rows[id]; !ok {
				delete(spent, id)
			}
		}
		c.JSON(200, gin.H{"usdUsed": spent, "usdPending": reserved, "usdBlocked": blocked, "tpmUsed": tpmUsed, "tpmPending": tpmPending, "rpmUsed": used, "keys": rows, "accounts": accounts(nil), "nameRefs": refs})
		return
	}
	var in struct {
		Action string
		Secret string
		Rule   managedRule
	}
	if json.NewDecoder(io.LimitReader(c.Request.Body, 131072)).Decode(&in) != nil {
		c.AbortWithStatus(400)
		return
	}
	r := in.Rule
	old, ok := rows[r.ID]
	secret := ""
	if in.Action == "create" {
		secret = in.Secret
		if secret == "" {
			secret = randomKey()
		}
		if !keyFormat.MatchString(secret) {
			failKey(c, 400, "请重新生成符合格式的密钥")
			return
		}
		if _, exists := rows[keyscope.Hash(secret)]; exists {
			failKey(c, 409, "密钥已存在，请重新生成")
			return
		}
		r.ID = keyscope.Hash(secret)
		r.Hint = "sk-••••" + secret[len(secret)-6:]
		r.Legacy = false
		r.Revision = 1
	} else {
		if !ok || r.Revision != old.Revision {
			failKey(c, 409, "密钥已变更，请刷新")
			return
		}
		r.Legacy = old.Legacy
		r.Hint = old.Hint
		r.Revision++
	}
	next := map[string]managedRule{}
	for k, v := range keyDB.rules {
		next[k] = v
	}
	switch in.Action {
	case "delete":
		if r.Legacy {
			failKey(c, 400, "原有密钥请在原配置中移除")
			return
		}
		delete(next, r.ID)
	case "toggle":
		old.Enabled = !old.Enabled
		old.Revision++
		next[r.ID] = old
	case "create", "save":
		if r.USD < 0 || r.USD > 1000000 || math.Abs(r.USD*1e6-math.Round(r.USD*1e6)) > 0.0002 || (r.USD > 0 && r.USD < 0.000001) {
			failKey(c, 400, "美元额度须在 0 到 1,000,000 之间，最多 6 位小数")
			return
		}
		if r.TPM < 0 || r.TPM > keyscope.MaxTPM {
			failKey(c, 400, "TPM 必须是 0 到 1000000000 之间的整数")
			return
		}
		if r.RPM < 0 || r.RPM > maxKeyRPM {
			failKey(c, 400, "RPM 必须是 0 到 1000000 之间的整数")
			return
		}
		r.Name = strings.TrimSpace(r.Name)
		if r.Name == "" || len(r.Name) > 180 || (r.Mode != "allow" && r.Mode != "deny") || (r.Mode == "allow" && len(r.Models) == 0) {
			failKey(c, 400, "请填写名称并核对模型范围")
			return
		}
		available := accounts(nil)
		for _, id := range r.Accounts {
			if !slices.ContainsFunc(available, func(a keyAccount) bool {
				return a.ID == id && (len(r.Providers) == 0 || slices.Contains(r.Providers, a.Provider))
			}) {
				failKey(c, 400, "账号不可用或不属于所选提供商")
				return
			}
		}
		next[r.ID] = r
	default:
		c.AbortWithStatus(400)
		return
	}
	b, err := json.Marshal(next)
	tmp := keyDB.path + ".new"
	if err != nil || os.WriteFile(tmp, b, 0600) != nil || os.Rename(tmp, keyDB.path) != nil {
		failKey(c, 500, "保存失败")
		return
	}
	keyDB.rules = next
	c.JSON(200, gin.H{"secret": secret, "id": r.ID})
}

var keyFormat = regexp.MustCompile("^sk-[A-Za-z0-9]{32}$")

func randomKey() string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	var buf [48]byte
	key := make([]byte, 0, 32)
	for {
		rand.Read(buf[:])
		for _, b := range buf {
			if b >= 248 {
				continue
			}
			key = append(key, alphabet[b%62])
			if len(key) == 32 {
				return "sk-" + string(key)
			}
		}
	}
}
func scopedAuth(c *gin.Context, native *sdkaccess.Result) (*sdkaccess.Result, *managedRule) {
	if keyDB.server == nil {
		return native, nil
	}
	keyDB.RLock()
	defer keyDB.RUnlock()
	if native != nil {
		r, ok := keyDB.rules[keyscope.Hash(native.Principal)]
		if ok {
			return native, &r
		}
		return native, nil
	}
	for _, k := range []string{strings.TrimSpace(strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")), c.GetHeader("X-Api-Key"), c.GetHeader("X-Goog-Api-Key"), c.Query("key"), c.Query("auth_token")} {
		if !strings.HasPrefix(k, "sk-") {
			continue
		}
		r, ok := keyDB.rules[keyscope.Hash(k)]
		if ok && !r.Legacy {
			return &sdkaccess.Result{Provider: sdkaccess.DefaultAccessProviderName, Principal: "managed-" + r.ID[:14]}, &r
		}
	}
	return nil, nil
}
func authorizeKey(c *gin.Context, r *keyscope.Rule) bool {
	if !r.Enabled {
		failKey(c, 401, "密钥已停用")
		return false
	}
	if r.Legacy && r.ChatImage == nil && r.CodexSearch == nil && len(r.Accounts)+len(r.Providers)+len(r.Models) == 0 && r.Mode == "deny" {
		return true
	}
	models := map[string]string{}
	for _, a := range accounts(r) {
		if !a.Disabled {
			for _, m := range a.Models {
				models[m] = a.Provider
			}
		}
	}
	path := c.Request.URL.Path
	// The video store enforces caller ownership. Authorize staging only for
	// keys with an eligible Codex Astra account. Never block owner cleanup.
	if (path == "/v1/files" && c.Request.Method == http.MethodPost && models["gpt-6.3-astra"] == "codex") ||
		(strings.HasPrefix(path, "/v1/files/") && c.Request.Method == http.MethodDelete) {
		c.Request = c.Request.WithContext(keyscope.With(c.Request.Context(), r))
		return true
	}
	if path == "/v1/models" && c.Request.Method == "GET" {
		data := []gin.H{}
		for m, p := range models {
			data = append(data, gin.H{"object": "model", "id": m, "owned_by": p, "created": 0})
		}
		sort.Slice(data, func(i, j int) bool { return data[i]["id"].(string) < data[j]["id"].(string) })
		c.AbortWithStatusJSON(200, gin.H{"object": "list", "data": data})
		return false
	}
	if c.Request.Method != http.MethodPost || !slices.Contains([]string{"/v1/chat/completions", "/v1/responses", "/v1/responses/compact", "/v1/completions", "/v1/messages", "/v1/messages/count_tokens", "/v1/embeddings", "/v1/images/generations", "/v1/images/edits", "/v1/audio/speech", "/v1/tts", "/v1/videos", "/v1/videos/generations", "/v1/videos/edits", "/v1/videos/extensions"}, path) {
		failKey(c, 403, "此接口未开放给受限密钥")
		return false
	}
	req := c.Request
	var body struct {
		Model string
		Tools []struct {
			Type, Model, Name string
			Function          struct{ Name string }
		}
		ToolChoice       json.RawMessage `json:"tool_choice"`
		WebSearchOptions json.RawMessage `json:"web_search_options"`
	}
	if strings.HasPrefix(c.ContentType(), "multipart/") {
		if path != "/v1/images/edits" {
			failKey(c, 400, "此接口需要 JSON 请求")
			return false
		}
		if req.ParseMultipartForm(8<<20) != nil || len(req.MultipartForm.Value["model"]) != 1 {
			failKey(c, 400, "请明确指定模型")
			return false
		}
		body.Model = req.MultipartForm.Value["model"][0]
	} else {
		b, err := io.ReadAll(http.MaxBytesReader(c.Writer, req.Body, 64<<20))
		req.Body.Close()
		if err != nil || json.Unmarshal(b, &body) != nil {
			failKey(c, 400, "请使用有效的 JSON 请求")
			return false
		}
		// Reject ambiguous duplicate fields before passing the request to alternate parsers.
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.Token()
		seen := map[string]bool{}
		for dec.More() {
			t, _ := dec.Token()
			name, _ := t.(string)
			var v json.RawMessage
			if seen[name] || dec.Decode(&v) != nil || (strings.EqualFold(name, "model") && name != "model") {
				failKey(c, 400, "请求字段重复或不规范")
				return false
			}
			seen[name] = true
		}
		req.Body = &replayBody{Reader: bytes.NewReader(b), raw: b}
	}
	model := thinking.ParseSuffix(body.Model).ModelName
	if models[model] == "" {
		failKey(c, 403, "该密钥无权使用此模型或没有可用账号")
		return false
	}
	r.DirectImage = strings.HasPrefix(path, "/v1/images/")
	r.ChatRequest = path == "/v1/chat/completions" || path == "/v1/responses"
	codex := models[model] == "codex"
	var choice struct{ Type, Name string }
	_ = json.Unmarshal(body.ToolChoice, &choice)
	if r.NoSearch() && codex && (keyscope.IsSearch(choice.Type) || len(body.WebSearchOptions) > 0 && string(body.WebSearchOptions) != "null") {
		failKey(c, 403, "此密钥已关闭 Codex 搜索")
		return false
	}
	if r.NoImage() && keyscope.IsImage(choice.Type, choice.Name) {
		failKey(c, 403, "此密钥未开放聊天生图")
		return false
	}
	for _, tool := range body.Tools {
		if r.NoSearch() && codex && keyscope.IsSearch(tool.Type) {
			failKey(c, 403, "此密钥已关闭 Codex 搜索")
			return false
		}
		if r.NoImage() && (keyscope.IsImage(tool.Type, tool.Name) || tool.Function.Name == "image_gen.imagegen") {
			failKey(c, 403, "此密钥未开放聊天生图")
			return false
		}
		if tool.Type == "image_generation" {
			m := tool.Model
			if m == "" {
				m = "gpt-image-2"
			}
			if models[m] == "" || !strings.HasPrefix(m, "gpt-image-") || models["gpt-image-2"] == "" {
				failKey(c, 403, "该密钥未授权此生图模型")
				return false
			}
		}
	}
	c.Request = req.WithContext(keyscope.With(req.Context(), r))
	return true
}
