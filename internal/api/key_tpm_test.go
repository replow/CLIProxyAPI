package api

import (
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/keyscope"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTPMHTTP(t *testing.T) {
	p := managedRule{Rule: keyscope.Rule{ID: "test", TPM: 200}}
	send := func(body string, code int) int64 {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body))
		in, ok := admitTokens(c, &p)
		if ok != (code == 200) || w.Code != code {
			t.Fatal(w.Code, w.Body.String())
		}
		if ok && keyscope.From(c.Request.Context()).Budget == nil {
			t.Fatal("missing meter")
		}
		return in
	}
	send(`{"input":"hello","max_output_tokens":200}`, 429)
	in := send(`{"input":"hello","max_output_tokens":180}`, 200)
	if in != 1 {
		t.Fatal(in)
	}
	if _, pending := keyscope.Tokens.Snapshot("test"); pending != 181 {
		t.Fatal(pending)
	}
	ticket := p.Budget
	send(`{"input":"hello","max_output_tokens":30}`, 429)
	ticket.Report(6)
	ticket.Finish(1)
	if u, pending := keyscope.Tokens.Snapshot("test"); u != 6 || pending != 0 {
		t.Fatal(u, pending)
	}
	i, o := estimateRequest([]byte(`{"messages":[{"role":"user","content":"hi"}],"n":3,"max_completion_tokens":20}`))
	if i < 2 || o != 60 {
		t.Fatal(i, o)
	}
	i, _ = estimateRequest([]byte(`{"input":[{"type":"input_image","image_url":"data:image/png;base64,aaaa"}]}`))
	if i != 256 {
		t.Fatal(i)
	}
}
