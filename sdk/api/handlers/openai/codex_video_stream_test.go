package openai

import (
	"fmt"
	"github.com/MoeForge/moego/ojson"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVideoSSE(t *testing.T) {
	w := httptest.NewRecorder()
	s := newVideoSSE(w, "gpt-6.3-astra", func() { t.Error("unexpected cancellation") })
	defer s.Close()
	s.Ready()
	if !w.Flushed || w.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatal("missing event stream")
	}
	send := func(text string) {
		s.Observe([]byte(fmt.Sprintf(`{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_test","delta":"%s"}`, text)))
	}
	send("not inspected")
	s.Read(map[string]any{"type": "video_read_call", "id": "vrc_1", "status": "completed"})
	s.Observe([]byte(`{"type":"response.function_call_arguments.delta","delta":"hidden"}`))
	s.Read(map[string]any{"type": "video_read_call", "id": "vrc_2", "status": "completed"})
	send("蓝")
	if !strings.Contains(w.Body.String(), "蓝") || strings.Contains(w.Body.String(), "response.completed") {
		t.Fatal("text was buffered")
	}
	send("色")
	s.Finish([]byte(`{"id":"different","object":"response","status":"completed","output":[{"type":"video_read_call","id":"vrc_1"},{"type":"video_read_call","id":"vrc_2"},{"type":"message","id":"msg_test","role":"assistant","content":[{"type":"output_text","text":"蓝色。"}]}],"usage":{"total_tokens":50}}`))
	seq := 0
	var got string
	var done bool
	for line := range strings.SplitSeq(w.Body.String(), "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		e := ojson.Parse(line[6:])
		if e.Get("sequence_number").Int() != int64(seq) || done {
			t.Fatal(line)
		}
		seq++
		switch e.Get("type").String() {
		case "response.output_text.delta":
			if e.Get("output_index").Int() != 2 {
				t.Fatal(line)
			}
			got += e.Get("delta").String()
		case "response.completed":
			done = true
			if e.Get("response.id").String() != s.id || e.Get("response.usage.total_tokens").Int() != 50 {
				t.Fatal(line)
			}
		}
	}
	if !done || got != "蓝色。" || strings.Contains(w.Body.String(), "hidden") {
		t.Fatal(w.Body.String())
	}
}

func TestVideoSSEFailureAndTerminalOnly(t *testing.T) {
	for _, kind := range []string{"completed", "failed", "incomplete"} {
		t.Run(kind, func(t *testing.T) {
			w := httptest.NewRecorder()
			s := newVideoSSE(w, "m", func() {})
			defer s.Close()
			s.Ready()
			if kind == "failed" {
				s.Fail()
			} else {
				s.Read(map[string]any{"type": "video_read_call", "id": "vrc_1"})
				s.Finish([]byte(fmt.Sprintf(`{"status":"%s","output":[{"type":"video_read_call","id":"vrc_1"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]}]}`, kind)))
				if !strings.Contains(w.Body.String(), "event: response.output_text.delta") {
					t.Fatal(w.Body.String())
				}
			}
			if strings.Count(w.Body.String(), "event: response."+kind+"\n") != 1 || (kind != "completed" && strings.Contains(w.Body.String(), "response.completed")) {
				t.Fatal(w.Body.String())
			}
		})
	}
}
