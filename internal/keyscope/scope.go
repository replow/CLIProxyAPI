package keyscope

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
)

type Rule struct {
	TPM                         int64
	Budget                      *Reservation `json:"-"`
	ChatImage, CodexSearch      *bool
	DirectImage, ChatRequest    bool `json:"-"`
	ID, Name, Hint, Mode        string
	Providers, Accounts, Models []string
	Enabled, Legacy             bool
	Revision                    int
}

func Hash(k string) string                 { h := sha256.Sum256([]byte(k)); return hex.EncodeToString(h[:]) }
func AccountID(provider, id string) string { return Hash(provider + "\x00" + id)[:24] }
func (r *Rule) Account(provider, id string) bool {
	return r == nil || ((len(r.Providers) == 0 || slices.Contains(r.Providers, provider)) && (len(r.Accounts) == 0 || slices.Contains(r.Accounts, AccountID(provider, id))))
}
func (r *Rule) Model(model string) bool {
	if r == nil {
		return true
	}
	match := slices.ContainsFunc(r.Models, func(m string) bool { return strings.EqualFold(m, model) })
	return r.Mode == "allow" && match || r.Mode == "deny" && !match
}

type key struct{}

func From(ctx context.Context) *Rule {
	if ctx == nil {
		return nil
	}
	r, _ := ctx.Value(key{}).(*Rule)
	return r
}
func With(ctx context.Context, r *Rule) context.Context {
	if r == nil {
		return ctx
	}
	return context.WithValue(ctx, key{}, r)
}

func (r *Rule) NoImage() bool {
	return r != nil && !r.DirectImage && (r.ChatImage != nil && !*r.ChatImage || !r.Model("gpt-image-2"))
}
func (r *Rule) NoSearch() bool { return r != nil && r.CodexSearch != nil && !*r.CodexSearch }
func IsSearch(t string) bool {
	return t == "web_search" || t == "web_search_preview" || strings.HasPrefix(t, "web_search_preview_")
}
func IsImage(t, name string) bool {
	return t == "image_generation" || t == "function" && name == "image_gen.imagegen" || t == "namespace" && name == "image_gen"
}
