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
	"sync"
	"testing"
)

const ergo = "global.amazon.ergo-1.0"

// Ergo's card takes efforts low through max and nothing else — "none"
// is a 400 — so the adapter offers exactly those, refuses off and
// minimal before sending, and refuses a temperature, which the shared
// adapter sends only with reasoning off.
func TestBedrockErgoCapabilities(t *testing.T) {
	m := Model{ID: ergo, API: APIBedrockResponses}
	want := []ThinkingLevel{"", ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingXHigh, ThinkingMax}
	if got := m.ThinkingLevels(); !slices.Equal(got, want) {
		t.Errorf("ThinkingLevels = %v, want %v", got, want)
	}
	if !m.SupportsStructuredOutput() || !m.SupportsToolChoice() {
		t.Errorf("Ergo: structured=%v toolChoice=%v, want both", m.SupportsStructuredOutput(), m.SupportsToolChoice())
	}
	if got := DeclaredModels(APIBedrockResponses); !slices.Equal(got, []string{ergo}) {
		t.Errorf("DeclaredModels(bedrock) = %v", got)
	}
	// The declaration is Bedrock's: the same id on OpenAI's API is no
	// declared model, and an OpenAI family is none on Bedrock's.
	if (Model{ID: ergo, API: APIOpenAIResponses}).SupportsStructuredOutput() || (Model{ID: "gpt-6-sol", API: APIBedrockResponses}).SupportsStructuredOutput() {
		t.Error("a declaration crossed APIs")
	}
	for _, level := range []ThinkingLevel{ThinkingOff, ThinkingMinimal} {
		if _, err := convertToResponsesRequest(m, Request{}, StreamOptions{ThinkingLevel: level}); err == nil || !strings.Contains(err.Error(), "Bedrock model") {
			t.Errorf("%s: err = %v, want Bedrock's refusal", level, err)
		}
	}
	temp := 0.5
	if _, err := convertToResponsesRequest(m, Request{}, StreamOptions{ThinkingLevel: ThinkingLow, Temperature: &temp}); err == nil {
		t.Error("a temperature was accepted for a model that always reasons")
	}
	req, err := convertToResponsesRequest(m, Request{OutputSchema: &Schema{Type: "object", Properties: Properties{{Name: "hex", Schema: Schema{Type: "string"}}}, Required: []string{"hex"}}, ToolChoice: ""}, StreamOptions{ThinkingLevel: ThinkingMax, MaxOutput: true})
	if err != nil {
		t.Fatal(err)
	}
	if req.Reasoning == nil || req.Reasoning.Effort != "max" || req.Store || req.MaxOutputTokens != 0 {
		t.Errorf("request = %+v: want effort max, store false, and no cap — Bedrock publishes none, and MaxOutput leaves its default in charge", req)
	}
	if _, err := ModelLimits(context.Background(), m); !errors.Is(err, ErrNoLimits) {
		t.Errorf("ModelLimits = %v, want ErrNoLimits", err)
	}
}

// Ergo reads text alone, and Bedrock refuses a whole request carrying
// an image, so the adapter refuses one before it is sent — a user's
// image or a tool's, anywhere in the history — and leaves the decision
// to Bedrock for a model it doesn't declare.
func TestBedrockTextOnlyModelRefusesImages(t *testing.T) {
	for _, tc := range []struct {
		model Model
		want  bool
	}{
		{Model{ID: ergo, API: APIBedrockResponses}, true},
		{Model{ID: "us.amazon.nova-pro-v1:0", API: APIBedrockResponses}, false},
		{Model{ID: ergo, API: APIOpenAIResponses}, false},
		{Model{ID: "gpt-6-sol", API: APIOpenAIResponses}, false},
	} {
		if got := tc.model.ReadsTextAlone(); got != tc.want {
			t.Errorf("%s on %s: ReadsTextAlone = %v, want %v", tc.model.ID, tc.model.API, got, tc.want)
		}
	}
	img := ImageContent{Type: "image", Data: "aGk=", MimeType: "image/png"}
	for name, req := range map[string]Request{
		"user":        {Messages: []Message{UserMessage{Content: []ContentBlock{TextContent{Text: "look"}, img}}}},
		"tool result": {Messages: []Message{UserMessage{Content: []ContentBlock{TextContent{Text: "look"}}}, AssistantMessage{Content: []ContentBlock{ToolCall{ID: "c", Name: "view"}}}, ToolResultMessage{ToolCallID: "c", Content: []ContentBlock{img}}}},
	} {
		if _, err := convertToResponsesRequest(Model{ID: ergo, API: APIBedrockResponses}, req, StreamOptions{}); err == nil || !strings.Contains(err.Error(), "reads text alone") {
			t.Errorf("%s: err = %v, want the text-only refusal", name, err)
		}
		if _, err := convertToResponsesRequest(Model{ID: "us.amazon.nova-pro-v1:0", API: APIBedrockResponses}, req, StreamOptions{}); err != nil {
			t.Errorf("%s: an undeclared model's images were refused: %v", name, err)
		}
	}
}

// A Bedrock model needs its Region's runtime and a key, which the
// package refuses to guess or send empty; neither refusal is a
// provider's.
func TestBedrockNeedsABaseURLAndAKey(t *testing.T) {
	for _, tc := range []struct {
		model Model
		named string
	}{
		{Model{ID: ergo, API: APIBedrockResponses, APIKey: "k"}, "BaseURL"},
		{Model{ID: ergo, API: APIBedrockResponses, BaseURL: "http://127.0.0.1:1/openai"}, "API key"},
	} {
		_, err := Stream(context.Background(), tc.model, Request{Messages: []Message{UserMessage{Content: []ContentBlock{TextContent{Text: "hi"}}}}}, StreamOptions{})
		if err == nil || !strings.Contains(err.Error(), tc.named) {
			t.Fatalf("err = %v, want the missing %s named", err, tc.named)
		}
		if Rejected(err) {
			t.Fatal("a local configuration error reads as a provider's refusal")
		}
	}
}

// A Bedrock round trip as its Responses API streams one (an obfuscation
// field on deltas, [DONE] after the terminal event): the request goes to
// BaseURL's /v1/responses with the caller's key, the turn's reasoning
// comes back as opaque state tagged with Bedrock's API, cache writes
// and reads leave the input bucket, and the next request replays the
// reasoning and the answer's phase to the same model on the same API —
// never to OpenAI's API, whose decryption key isn't Bedrock's.
func TestBedrockRoundTripReplaysItsOwnReasoning(t *testing.T) {
	turns := []string{
		strings.Join([]string{
			`data: {"type":"response.created","response":{"id":"resp_1","status":"in_progress","output":[]}}`,
			`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"rs_1","encrypted_content":"rsn_ciphertext","summary":[]}}`,
			`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"reasoning","id":"rs_1","encrypted_content":"rsn_ciphertext","summary":[]}}`,
			`data: {"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"get_weather","arguments":""}}`,
			`data: {"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":1,"delta":"{\"city\":\"Chicago\"}","obfuscation":"abc"}`,
			`data: {"type":"response.output_item.done","output_index":1,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"get_weather","arguments":"{\"city\":\"Chicago\"}","status":"completed"}}`,
			`data: {"type":"response.completed","response":{"id":"resp_1","status":"completed","model":"global.amazon.ergo-1.0","output":[{"type":"reasoning","id":"rs_1","encrypted_content":"rsn_ciphertext","summary":[],"content":[]},{"type":"function_call","id":"fc_1","call_id":"call_1","name":"get_weather","arguments":"{\"city\":\"Chicago\"}","status":"completed"}],"usage":{"input_tokens":12037,"input_tokens_details":{"cache_write_tokens":12033,"cached_tokens":0},"output_tokens":36,"output_tokens_details":{"reasoning_tokens":20},"total_tokens":12073}}}`,
			`data: [DONE]`, ``,
		}, "\n\n"),
		strings.Join([]string{
			`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","phase":"final_answer","role":"assistant","status":"in_progress","content":[]}}`,
			`data: {"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"41F","obfuscation":"abcdefghij"}`,
			`data: {"type":"response.completed","response":{"id":"resp_2","status":"completed","output":[{"type":"message","id":"msg_1","phase":"final_answer","role":"assistant","status":"completed","content":[{"type":"output_text","text":"41F","annotations":[],"logprobs":[]}]}],"usage":{"input_tokens":12099,"input_tokens_details":{"cache_write_tokens":0,"cached_tokens":12033},"output_tokens":9,"total_tokens":12108}}}`,
			`data: [DONE]`, ``,
		}, "\n\n"),
	}
	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/openai/v1/responses" || r.Header.Get("Authorization") != "Bearer bedrock-api-key-test" {
			http.Error(w, "wrong path or key: "+r.URL.Path, http.StatusBadRequest)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		mu.Lock()
		n := len(bodies)
		bodies = append(bodies, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, turns[n])
	}))
	defer srv.Close()

	model := Model{ID: ergo, API: APIBedrockResponses, Provider: "bedrock", BaseURL: srv.URL + "/openai", APIKey: "bedrock-api-key-test"}
	tools := []Tool{{Name: "get_weather", Description: "weather", Parameters: struct {
		City string `json:"city"`
	}{}}}
	history := []Message{UserMessage{Content: []ContentBlock{TextContent{Text: "Weather in Chicago?"}}}}
	h, err := Stream(context.Background(), model, Request{Messages: history, Tools: tools}, StreamOptions{ThinkingLevel: ThinkingLow})
	if err != nil {
		t.Fatal(err)
	}
	first, err := h.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if first.StopReason != StopReasonToolUse || first.API != APIBedrockResponses {
		t.Fatalf("first turn: stop %s api %s", first.StopReason, first.API)
	}
	if u := first.Usage; u.Input != 4 || u.CacheWrite != 12033 || u.CacheRead != 0 || u.Output != 36 {
		t.Errorf("first usage = %+v, want 4 uncached, 12033 written, 36 out", u)
	}
	opaque := slices.IndexFunc(first.Content, func(b ContentBlock) bool { _, ok := b.(OpaqueContent); return ok })
	if opaque < 0 || first.Content[opaque].(OpaqueContent).API != APIBedrockResponses {
		t.Fatalf("reasoning state = %+v, want opaque content tagged with Bedrock's API", first.Content)
	}

	history = append(history, first, ToolResultMessage{ToolCallID: "call_1", ToolName: "get_weather", Content: []ContentBlock{TextContent{Text: "41F"}}})
	h, err = Stream(context.Background(), model, Request{Messages: history, Tools: tools}, StreamOptions{ThinkingLevel: ThinkingLow})
	if err != nil {
		t.Fatal(err)
	}
	second, err := h.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if u := second.Usage; u.Input != 66 || u.CacheRead != 12033 || u.CacheWrite != 0 {
		t.Errorf("second usage = %+v, want 66 uncached, 12033 read", u)
	}
	if text := second.Content[0].(TextContent); text.Text != "41F" || text.Message == nil || text.Message.API != APIBedrockResponses || text.Message.Phase != "final_answer" {
		t.Errorf("answer = %+v, want its phase kept under Bedrock's API", text)
	}
	replayed, _ := json.Marshal(bodies[1]["input"])
	if !strings.Contains(string(replayed), "rsn_ciphertext") || !strings.Contains(string(replayed), `"function_call_output"`) {
		t.Errorf("second request input %s: want the reasoning replayed beside the call and its output", replayed)
	}
	if bodies[1]["reasoning"].(map[string]any)["effort"] != "low" || bodies[1]["store"] != false {
		t.Errorf("second request: reasoning %v store %v", bodies[1]["reasoning"], bodies[1]["store"])
	}

	// The same history sent to OpenAI's API leaves Bedrock's state behind.
	openai := convertMessagesToResponsesInputForModel(Model{ID: ergo, API: APIOpenAIResponses, Provider: "bedrock", BaseURL: model.BaseURL}, history)
	if b, _ := json.Marshal(openai); strings.Contains(string(b), "rsn_ciphertext") {
		t.Error("Bedrock's reasoning was replayed to OpenAI's API")
	}
}
