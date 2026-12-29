package llm

import (
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
)

const deepseek1214 = "deepseek/deepseek-v4.1-flash-1214"

// Each OpenRouter model is declared with what OpenRouter's catalog says of
// it, and the route leaves the host to OpenRouter.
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
	route, ok := RouteFor(deepseek1214)
	if want := (RouteProvider{Quantizations: []string{"fp8"}, ZDR: true, DataCollection: "deny", RequireParameters: true}); !ok || !reflect.DeepEqual(route.Provider, want) || route.ServiceTier != "default" {
		t.Errorf("route = %+v, want zero retention at the declared precision and the standard tier", route)
	}
	for id, m := range openRouterModels {
		if m.precision == "" {
			t.Errorf("%s states no precision, so a host may serve it at any", id)
		}
	}
	if _, ok := RouteFor("someone/undeclared"); ok {
		t.Error("an undeclared model has a route")
	}
}

// A call streams over the Messages wire to OpenRouter's endpoint with its
// key as a bearer, carrying its route, and the answer says who served it and
// what it was charged.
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
		_, _ = io.WriteString(w, `data: {"type":"message_start","message":{"usage":{"input_tokens":0,"output_tokens":0,"cache_read_input_tokens":null},"provider":"Ionstream"}}`+"\n\n"+
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`+"\n\n"+
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`+"\n\n"+
			`data: {"type":"content_block_stop","index":0}`+"\n\n"+
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":7,"cache_read_input_tokens":3,"output_tokens":5,"cost":8.6e-7,"is_byok":false}}`+"\n\n"+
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
	if len(body.Provider) != 4 || !reflect.DeepEqual(body.Provider["quantizations"], []any{"fp8"}) || body.Provider["require_parameters"] != true || body.Provider["zdr"] != true || body.Provider["data_collection"] != "deny" || body.ServiceTier != "default" {
		t.Errorf("routed %v at %q", body.Provider, body.ServiceTier)
	}
	if len(body.Plugins) != 1 || body.Plugins[0].ID != "file-parser" || body.Plugins[0].PDF.Engine != "cloudflare-ai" {
		t.Errorf("plugins = %+v, want the free PDF parser alone", body.Plugins)
	}
	if msg.Usage.Input != 7 || msg.Usage.CacheRead != 3 || msg.Usage.Output != 5 {
		t.Errorf("usage = %+v", msg.Usage)
	}
	if msg.Host != "Ionstream" || msg.Usage.ChargedUSD == nil || *msg.Usage.ChargedUSD != 8.6e-7 {
		t.Errorf("served by %q for %v, want Ionstream's $8.6e-7", msg.Host, msg.Usage.ChargedUSD)
	}
}
