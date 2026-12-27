package handlers

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
)

func TestCostObserverSurvivesDetachedHandler(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	var calls int
	requestCtx := usage.WithCostObserver(context.Background(), func(r usage.Record) { calls++ })
	c.Request = httptest.NewRequestWithContext(requestCtx, "POST", "/v1/chat/completions", nil)
	handler := new(BaseAPIHandler)
	ctx, cancel := handler.GetContextWithCancel(nil, c, context.Background())
	defer cancel()
	m := usage.NewManager(4)
	defer m.Stop()
	m.Publish(ctx, usage.Record{Model: "test"})
	m.Publish(ctx, usage.Record{Generate: usage.GenerateFlag(false)})
	m.Publish(context.Background(), usage.Record{Model: "test"})
	if calls != 1 {
		t.Fatalf("got %d charges, expected only the generated response", calls)
	}
}
