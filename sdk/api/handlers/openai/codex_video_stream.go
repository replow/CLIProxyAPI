package openai

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/MoeForge/moego/ojson"
	"github.com/google/uuid"
)

// videoSSE presents all reads and the answer as a single Responses stream.
// Only the keepalive writer runs concurrently with the inference loop.
type videoSSE struct {
	w                http.ResponseWriter
	cancel           func()
	mu               sync.Mutex
	stop             chan struct{}
	stopped          bool
	started          bool
	id, model        string
	created          int64
	seq, next, reads int
	pending          map[int]string
	messageID        string
	text             strings.Builder
	skip             bool
}

func newVideoSSE(w http.ResponseWriter, model string, cancel func()) *videoSSE {
	return &videoSSE{w: w, cancel: cancel, stop: make(chan struct{}), model: model, id: "resp_" + uuid.NewString(), created: time.Now().Unix(), pending: make(map[int]string)}
}

func (s *videoSSE) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.stopped {
		close(s.stop)
		s.stopped = true
	}
}

func (s *videoSSE) write(frame string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return
	}
	if _, err := fmt.Fprint(s.w, frame); err != nil {
		s.stopped = true
		close(s.stop)
		s.cancel()
		return
	}
	if f, ok := s.w.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *videoSSE) emit(kind string, fields map[string]any) {
	fields["type"] = "response." + kind
	fields["sequence_number"] = s.seq
	s.seq++
	data, err := json.Marshal(fields)
	if err != nil {
		s.Close()
		s.cancel()
		return
	}
	s.write("event: response." + kind + "\ndata: " + string(data) + "\n\n")
}

func (s *videoSSE) initial(status string) map[string]any {
	return map[string]any{"id": s.id, "object": "response", "model": s.model, "created_at": s.created, "status": status, "output": []any{}, "error": nil, "usage": nil, "tools": []any{map[string]string{"type": "video_read", "execution": "server"}}}
}

func (s *videoSSE) Ready() {
	if s.started {
		return
	}
	s.started = true
	h := s.w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store, no-transform")
	h.Set("X-Accel-Buffering", "no")
	h.Del("Content-Length")
	for _, kind := range []string{"created", "in_progress"} {
		s.emit(kind, map[string]any{"response": s.initial("in_progress")})
	}
	go func() {
		ticker := time.NewTicker(12 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-ticker.C:
				s.write(": keep-alive\n\n")
			}
		}
	}()
}

func (s *videoSSE) Fail() {
	r := s.initial("failed")
	r["error"] = map[string]string{"code": "server_error", "message": "Video processing failed. The recording may already have been uploaded."}
	s.emit("failed", map[string]any{"response": r})
	s.Close()
}

func (s *videoSSE) item(item any) {
	for _, kind := range []string{"output_item.added", "output_item.done"} {
		s.emit(kind, map[string]any{"output_index": s.next, "item": item})
	}
	s.next++
}

func (s *videoSSE) Read(info map[string]any) {
	if s.messageID != "" {
		s.Fail()
		s.cancel()
		return
	}
	clear(s.pending)
	s.skip = false
	s.item(info)
	s.reads++
}

func (s *videoSSE) part(kind string, fields map[string]any) {
	fields["output_index"] = s.next
	fields["item_id"] = s.messageID
	fields["content_index"] = 0
	s.emit(kind, fields)
}

func (s *videoSSE) beginMessage(id string) {
	s.messageID = id
	s.emit("output_item.added", map[string]any{"output_index": s.next, "item": map[string]any{
		"id": id, "type": "message", "role": "assistant", "status": "in_progress", "content": []any{},
	}})
	s.part("content_part.added", map[string]any{"part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}}})
}

func (s *videoSSE) delta(text string) {
	if text == "" {
		return
	}
	s.text.WriteString(text)
	s.part("output_text.delta", map[string]any{"delta": text, "logprobs": []any{}})
}

// Omit tool arguments, intermediate commentary and raw tool responses.
// Delay reasoning items until the first answer delta confirms their turn.
func (s *videoSSE) Observe(data []byte) {
	if s.reads == 0 || s.skip {
		return
	}
	e := ojson.ParseBytes(data)
	idx := int(e.Get("output_index").Int())
	switch e.Get("type").String() {
	case "response.output_item.added", "response.output_item.done":
		item := e.Get("item")
		if item.Get("type").String() == "function_call" || item.Get("phase").String() == "commentary" {
			s.skip = true
		} else if item.Get("type").String() == "reasoning" && e.Get("type").String() == "response.output_item.done" {
			s.pending[idx] = strings.Clone(item.Raw)
		}
	case "response.output_text.delta":
		id := e.Get("item_id").String()
		if id == "" || e.Get("content_index").Int() != 0 || idx < 0 || idx > len(s.pending) {
			return
		}
		if s.messageID == "" {
			for i := 0; i < idx; i++ {
				if s.pending[i] == "" {
					return
				}
			}
			for i := 0; i < idx; i++ {
				s.item(json.RawMessage(s.pending[i]))
			}
			s.beginMessage(strings.Clone(id))
		}
		if s.messageID == id {
			s.delta(e.Get("delta").String())
		}
	}
}

// Reconcile deltas with the canonical aggregate, including servers that
// supply only response.completed or omit the last few deltas.
func (s *videoSSE) Finish(body []byte) {
	if !s.started {
		s.Ready()
	}
	final := ojson.NewDoc(body)
	status := final.Get("status").String()
	if (status != "completed" && status != "incomplete") || !final.Get("output").IsArray() {
		s.Fail()
		return
	}
	if final.Set("id", s.id) != nil || final.Set("created_at", s.created) != nil || final.Set("model", s.model) != nil {
		s.Fail()
		return
	}
	items := final.Get("output").Array()
	if s.reads == 0 || s.next > len(items) {
		s.Fail()
		return
	}
	for i := s.next; i < len(items); i++ {
		item := items[i]
		content := item.Get("content").Array()
		if item.Get("type").String() != "message" || len(content) != 1 || content[0].Get("type").String() != "output_text" {
			if s.messageID != "" {
				s.Fail()
				return
			}
			s.item(json.RawMessage(item.Raw))
			continue
		}
		id := item.Get("id").String()
		if id == "" {
			id = "msg_" + uuid.NewString()
			if final.Set(fmt.Sprintf("output.%d.id", i), id) != nil {
				s.Fail()
				return
			}
			item = final.Get(fmt.Sprintf("output.%d", i))
		}
		if s.messageID == "" {
			s.beginMessage(id)
		}
		text := content[0].Get("text").String()
		if id != s.messageID || !strings.HasPrefix(text, s.text.String()) {
			s.Fail()
			return
		}
		s.delta(text[s.text.Len():])
		s.part("output_text.done", map[string]any{"text": text, "logprobs": []any{}})
		s.part("content_part.done", map[string]any{"part": json.RawMessage(content[0].Raw)})
		s.emit("output_item.done", map[string]any{"output_index": s.next, "item": json.RawMessage(item.Raw)})
		s.messageID = ""
		s.text.Reset()
		s.next++
	}
	if s.messageID != "" {
		s.Fail()
		return
	}
	s.emit(status, map[string]any{"response": json.RawMessage(final.Bytes())})
	s.Close()
}
