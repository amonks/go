package llm

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// The Z.ai roster is the models Z.ai lists that have a page and a price,
// each declared with its page's facts: the models that always think at
// low, high and max alone; GLM-5.2 at every level it documents, off
// included, four served as another; the older models off or as they decide, no effort; windows
// and image input as each page states them.
func TestZaiDeclarations(t *testing.T) {
	want := []string{"glm-4.5", "glm-4.5-air", "glm-4.6", "glm-4.7", "glm-5", "glm-5.1", "glm-5.2", "glm-5.3", "glm-5.3-flash", "glm-5.3-flashx", "glm-5.3-flashx-legal", "glm-5.4"}
	if got := DeclaredModels(APIZaiMessages); !slices.Equal(got, want) {
		t.Errorf("DeclaredModels(zai) = %v, want %v", got, want)
	}
	for _, tc := range []struct {
		id     string
		levels []ThinkingLevel
		window int
		text   bool
	}{
		{"glm-5.4", []ThinkingLevel{"", ThinkingLow, ThinkingHigh, ThinkingMax}, 1_000_000, false},
		{"glm-5.3", []ThinkingLevel{"", ThinkingLow, ThinkingHigh, ThinkingMax}, 1_000_000, true},
		{"glm-5.3-flash", []ThinkingLevel{"", ThinkingLow, ThinkingHigh, ThinkingMax}, 1_000_000, false},
		{"glm-5.3-flashx-legal", []ThinkingLevel{"", ThinkingLow, ThinkingHigh, ThinkingMax}, 1_000_000, false},
		{"glm-5.2", []ThinkingLevel{"", ThinkingOff, ThinkingMinimal, ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingXHigh, ThinkingMax}, 1_000_000, true},
		{"glm-5.1", []ThinkingLevel{"", ThinkingOff}, 200_000, true},
		{"glm-4.5-air", []ThinkingLevel{"", ThinkingOff}, 128_000, true},
	} {
		m := Model{ID: tc.id, API: APIZaiMessages}
		if got := m.ThinkingLevels(); !slices.Equal(got, tc.levels) {
			t.Errorf("%s: ThinkingLevels = %v, want %v", tc.id, got, tc.levels)
		}
		if w, ok := ContextWindow(APIZaiMessages, tc.id); !ok || w != tc.window {
			t.Errorf("%s: ContextWindow = %d, %v; want %d", tc.id, w, ok, tc.window)
		}
		if m.ReadsTextAlone() != tc.text {
			t.Errorf("%s: ReadsTextAlone = %v, want %v", tc.id, m.ReadsTextAlone(), tc.text)
		}
		// Z.ai documents no native structured output and no forced tool
		// on its Messages API: no claim of either, so no tier takes one.
		if m.SupportsStructuredOutput() || m.SupportsToolChoice() {
			t.Errorf("%s claims structured output or a forced tool", tc.id)
		}
	}
	// The declaration is Z.ai's: an id on another API is none of its, and
	// an unknown GLM id promises nothing.
	if _, ok := ContextWindow(APIAnthropicMessages, "glm-5.4"); ok {
		t.Error("a Z.ai window crossed APIs")
	}
	if (Model{ID: "glm-9", API: APIZaiMessages}).SupportsThinkingLevel(ThinkingOff) {
		t.Error("an undeclared GLM model promises a level")
	}
	// GLM-5.2 takes every level it documents and serves four as
	// another, as its page says; every other model serves each level it
	// takes as itself.
	glm52 := Model{ID: "glm-5.2", API: APIZaiMessages}
	for level, want := range map[ThinkingLevel]ThinkingLevel{
		ThinkingOff: ThinkingOff, ThinkingMinimal: ThinkingOff, ThinkingLow: ThinkingHigh, ThinkingMedium: ThinkingHigh,
		ThinkingHigh: ThinkingHigh, ThinkingXHigh: ThinkingMax, ThinkingMax: ThinkingMax,
	} {
		if got := glm52.ThinkingLevelServedAs(level); got != want {
			t.Errorf("glm-5.2 serves %s as %s, want %s", level, got, want)
		}
	}
	for _, id := range DeclaredModels(APIZaiMessages) {
		if id == "glm-5.2" {
			continue
		}
		m := Model{ID: id, API: APIZaiMessages}
		for _, level := range m.ThinkingLevels() {
			if got := m.ThinkingLevelServedAs(level); got != level {
				t.Errorf("%s serves %s as %s", id, level, got)
			}
		}
	}
	if got := (Model{ID: "glm-5.2", API: APIAnthropicMessages}).ThinkingLevelServedAs(ThinkingLow); got != ThinkingLow {
		t.Errorf("GLM-5.2's mapping crossed APIs: low served as %s", got)
	}
	if w, ok := ContextWindow(APIBedrockResponses, ergo); !ok || w != 1_000_000 {
		t.Errorf("Ergo's window = %d, %v", w, ok)
	}
}

// GLM streams over the Messages wire: Z.ai's endpoint and key, thinking as
// Z.ai names it, and the usage its final delta states, its start counting
// nothing.
func TestZaiStreams(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != "k" {
			t.Errorf("%s with key %q", r.URL.Path, r.Header.Get("x-api-key"))
		}
		body = nil
		_ = json.UnmarshalRead(r.Body, &body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"type":"message_start","message":{"usage":{"input_tokens":0,"output_tokens":0}}}`+"\n\n"+
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`+"\n\n"+
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hm"}}`+"\n\n"+
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig"}}`+"\n\n"+
			`data: {"type":"content_block_stop","index":0}`+"\n\n"+
			`data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`+"\n\n"+
			`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"hi"}}`+"\n\n"+
			`data: {"type":"content_block_stop","index":1}`+"\n\n"+
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":7,"cache_read_input_tokens":3,"output_tokens":5}}`+"\n\n"+
			`data: {"type":"message_stop"}`+"\n\n")
	}))
	defer srv.Close()
	ask := Request{Messages: []Message{UserMessage{Role: "user", Content: []ContentBlock{TextContent{Type: "text", Text: "hello"}}}}}
	for _, tc := range []struct {
		id               string
		level            ThinkingLevel
		thinking, effort any
		max              float64
	}{
		{"glm-5.4", "", nil, nil, 128_000},
		{"glm-5.4", ThinkingMax, "adaptive", "max", 128_000},
		// minimal is Z.ai's own name, not the low that Claude takes for it:
		// GLM-5.2 serves its low as high.
		{"glm-5.2", ThinkingMinimal, "adaptive", "minimal", 128_000},
		{"glm-4.5", ThinkingOff, "disabled", nil, 96_000},
	} {
		model := Model{ID: tc.id, API: APIZaiMessages, Provider: "zai", BaseURL: srv.URL, APIKey: "k"}
		lim, err := ModelLimits(context.Background(), model)
		if err != nil {
			t.Fatal(err)
		}
		model.MaxTokens = lim.MaxTokens
		handle, err := Stream(context.Background(), model, ask, StreamOptions{MaxOutput: true, ThinkingLevel: tc.level})
		if err != nil {
			t.Fatalf("%s at %q: %v", tc.id, tc.level, err)
		}
		msg, err := handle.Wait()
		if err != nil {
			t.Fatalf("%s at %q: %v", tc.id, tc.level, err)
		}
		var thinking, effort any
		if m, ok := body["thinking"].(map[string]any); ok {
			thinking = m["type"]
		}
		if m, ok := body["output_config"].(map[string]any); ok {
			effort = m["effort"]
		}
		if thinking != tc.thinking || effort != tc.effort || body["max_tokens"] != tc.max || body["model"] != tc.id {
			t.Errorf("%s at %q sent %v", tc.id, tc.level, body)
		}
		if msg.Usage.Input != 7 || msg.Usage.CacheRead != 3 || msg.Usage.Output != 5 {
			t.Errorf("usage = %+v", msg.Usage)
		}
		// Its signed thinking replays to the model that thought it.
		replay := convertContentBlocksToAnthropic(model, msg.Content)
		if len(replay) != 2 || replay[0].Signature != "sig" || replay[1].Text != "hi" {
			t.Errorf("replayed as %+v", replay)
		}
	}
}

// What Z.ai's pages rule out is refused before anything is sent.
func TestZaiRefusals(t *testing.T) {
	image := []Message{UserMessage{Role: "user", Content: []ContentBlock{ImageContent{Type: "image", Data: "AA==", MimeType: "image/png"}}}}
	for name, tc := range map[string]struct {
		id   string
		req  Request
		opts StreamOptions
		want string
	}{
		"thinking off where it always thinks": {"glm-5.4", Request{}, StreamOptions{ThinkingLevel: ThinkingOff}, `thinking level "off"`},
		"an effort it doesn't have":           {"glm-5.4", Request{}, StreamOptions{ThinkingLevel: ThinkingMedium}, `thinking level "medium"`},
		"an image to a text model":            {"glm-5.3", Request{Messages: image}, StreamOptions{}, "text alone"},
		"a forced tool":                       {"glm-5.4", Request{ToolChoice: "x"}, StreamOptions{}, "forced tool"},
		"structured output":                   {"glm-5.4", Request{OutputSchema: &Schema{Type: "object"}}, StreamOptions{}, "structured-output"},
	} {
		model := Model{ID: tc.id, API: APIZaiMessages, BaseURL: "http://127.0.0.1:1", APIKey: "k", MaxTokens: 128_000}
		if _, err := Stream(context.Background(), model, tc.req, tc.opts); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want a refusal saying %q", name, err, tc.want)
		}
	}
	if _, err := ModelLimits(context.Background(), Model{ID: "glm-9", API: APIZaiMessages}); !errors.Is(err, ErrModelNotFound) {
		t.Errorf("an undeclared model's limits: %v", err)
	}
}
