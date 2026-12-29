package llm

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const deepseek1214 = "deepseek/deepseek-v4.1-flash-1214"

// Each OpenRouter model is declared with what OpenRouter's catalog says of
// it, and with the hosts that may serve it: a model with none would be
// routed to any host at any price.
func TestOpenRouterDeclarations(t *testing.T) {
	if got := DeclaredModels(APIOpenRouterMessages); !slices.Equal(got, []string{deepseek1214}) {
		t.Errorf("DeclaredModels(openrouter) = %v", got)
	}
	m := Model{ID: deepseek1214, API: APIOpenRouterMessages}
	if got, want := m.ThinkingLevels(), []ThinkingLevel{"", ThinkingOff, ThinkingLow, ThinkingHigh, ThinkingMax}; !slices.Equal(got, want) {
		t.Errorf("ThinkingLevels = %v, want %v", got, want)
	}
	if w, ok := ContextWindow(APIOpenRouterMessages, deepseek1214); !ok || w != 1_048_576 {
		t.Errorf("ContextWindow = %d, %v", w, ok)
	}
	if m.ReadsTextAlone() || m.SupportsStructuredOutput() || m.SupportsToolChoice() {
		t.Error("1214 reads images, and claims neither structured output nor a forced tool")
	}
	for _, id := range DeclaredModels(APIOpenRouterMessages) {
		route, ok := RouteFor(id)
		if !ok || len(route.Provider.Only) == 0 || route.Provider.Sort != "price" || !route.Provider.ZDR || route.Provider.DataCollection != "deny" || route.ServiceTier != "default" {
			t.Errorf("%s routes %+v, %v; want named hosts sorted by price, zero retention, the standard tier", id, route, ok)
		}
	}
	if _, ok := RouteFor("glm-5.4"); ok {
		t.Error("a model not declared on OpenRouter has a route")
	}
}

// A call streams over the Messages wire to OpenRouter's endpoint with its
// key as a bearer, carrying its route.
func TestOpenRouterStreams(t *testing.T) {
	var body struct {
		Model       string         `json:"model"`
		Provider    map[string]any `json:"provider"`
		ServiceTier string         `json:"service_tier"`
		Plugins     []struct {
			ID  string `json:"id"`
			PDF struct {
				Engine string `json:"engine"`
			} `json:"pdf"`
		} `json:"plugins"`
		Thinking struct {
			Type string `json:"type"`
		} `json:"thinking"`
		OutputConfig struct {
			Effort string `json:"effort"`
		} `json:"output_config"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || r.Header.Get("Authorization") != "Bearer k" || r.Header.Get("x-api-key") != "" {
			t.Errorf("%s with Authorization %q, x-api-key %q", r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("x-api-key"))
		}
		if err := json.UnmarshalRead(r.Body, &body); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"type":"message_start","message":{"usage":{"input_tokens":0,"output_tokens":0}}}`+"\n\n"+
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`+"\n\n"+
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`+"\n\n"+
			`data: {"type":"content_block_stop","index":0}`+"\n\n"+
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":7,"cache_read_input_tokens":3,"output_tokens":5}}`+"\n\n"+
			`data: {"type":"message_stop"}`+"\n\n")
	}))
	defer srv.Close()
	model := Model{ID: deepseek1214, API: APIOpenRouterMessages, Provider: "openrouter", BaseURL: srv.URL, APIKey: "k"}
	ask := Request{Messages: []Message{UserMessage{Role: "user", Content: []ContentBlock{TextContent{Type: "text", Text: "hello"}}}}}
	lim, err := ModelLimits(context.Background(), model)
	if err != nil {
		t.Fatal(err)
	}
	model.MaxTokens = lim.MaxTokens
	handle, err := Stream(context.Background(), model, ask, StreamOptions{MaxOutput: true, ThinkingLevel: ThinkingLow})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := handle.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if body.Model != deepseek1214 || body.Thinking.Type != "adaptive" || body.OutputConfig.Effort != "low" {
		t.Errorf("sent %+v", body)
	}
	if only, _ := body.Provider["only"].([]any); len(only) != 2 || body.Provider["sort"] != "price" || body.Provider["zdr"] != true || body.Provider["data_collection"] != "deny" || body.ServiceTier != "default" {
		t.Errorf("routed %v at %q", body.Provider, body.ServiceTier)
	}
	if len(body.Plugins) != 1 || body.Plugins[0].ID != "file-parser" || body.Plugins[0].PDF.Engine != "cloudflare-ai" {
		t.Errorf("plugins = %+v, want the free PDF parser alone", body.Plugins)
	}
	if msg.Usage.Input != 7 || msg.Usage.CacheRead != 3 || msg.Usage.Output != 5 {
		t.Errorf("usage = %+v", msg.Usage)
	}
	// Unrouted, a model could be served by any host at any price.
	model.ID = "deepseek/deepseek-v9"
	if _, err := Stream(context.Background(), model, ask, StreamOptions{}); err == nil || !strings.Contains(err.Error(), "no hosts") {
		t.Errorf("an undeclared model: %v, want a refusal", err)
	}
}
