package llm

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestResponsesTerminalContract(t *testing.T) {
	for _, tc := range []struct{ name, stream, want string }{
		{"eof", `data: {"type":"response.output_text.delta","delta":"partial"}` + "\n", "terminal"},
		{"malformed", "data: {broken}\n", "decode"},
		{"missing response", `data: {"type":"response.completed"}` + "\n", "terminal"},
		{"wrong status", `data: {"type":"response.completed","response":{"status":"failed"}}` + "\n", "status"},
		{"failed", `data: {"type":"response.failed","response":{"status":"failed","error":{"code":"server_error","message":"provider broke"}}}` + "\n", "provider broke"},
		{"error", `data: {"type":"error","code":"server_error","message":"stream broke"}` + "\n", "stream broke"},
		{"unrecognized incomplete", `data: {"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"something_new"}}}` + "\n", "something_new"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, events, err := runStreamResult(processResponsesStream, Model{}, tc.stream)
			if err == nil {
				t.Fatal("stream silently succeeded")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error=%v, want %s", err, tc.want)
			}
			for _, e := range events {
				if _, ok := e.(DoneEvent); ok {
					t.Fatal("failure emitted DoneEvent")
				}
			}
		})
	}
}

func TestResponsesIncompletePreservesUsage(t *testing.T) {
	stream := `data: {"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":3,"output_tokens":7,"total_tokens":10,"input_tokens_details":{"cached_tokens":2}}}}` + "\n"
	m := runStream(t, processResponsesStream, Model{}, stream)
	if m.StopReason != StopReasonMaxTokens || m.Usage.Output != 7 || m.Usage.CacheRead != 2 {
		t.Fatalf("message=%+v", m)
	}
}

func TestResponsesRequestStatelessAndThinking(t *testing.T) {
	for _, tc := range []struct {
		model  string
		level  ThinkingLevel
		effort string
		valid  bool
	}{
		{"gpt-5.6-sol", ThinkingOff, "none", true}, {"gpt-5.6-sol", ThinkingMedium, "medium", true}, {"gpt-5.6-sol", ThinkingMinimal, "", false}, {"gpt-6-astra", ThinkingOff, "", false}, {"gpt-6-astra", ThinkingHigh, "high", true}, {"unknown", ThinkingOff, "", false},
	} {
		t.Run(tc.model+string(tc.level), func(t *testing.T) {
			req, err := convertToResponsesRequest(Model{ID: tc.model}, Request{}, StreamOptions{ThinkingLevel: tc.level})
			if !tc.valid {
				if err == nil {
					t.Fatal("unsupported effort accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(req, json.Deterministic(true))
			var v map[string]any
			json.Unmarshal(b, &v)
			if v["store"] != false {
				t.Fatalf("store=%v", v["store"])
			}
			if !strings.Contains(string(b), "reasoning.encrypted_content") {
				t.Fatal("missing encrypted reasoning request")
			}
			if tc.effort != "" && v["reasoning"].(map[string]any)["effort"] != tc.effort {
				t.Fatalf("reasoning=%v", v["reasoning"])
			}
		})
	}
}

func TestOpaqueResponsesStateDoesNotReachOtherProviders(t *testing.T) {
	messages := []Message{AssistantMessage{Content: []ContentBlock{OpaqueContent{API: APIOpenAIResponses, Model: "gpt-5.6-sol", Data: jsontext.Value(`{"type":"reasoning","encrypted_content":"secret-ciphertext"}`)}, TextContent{Text: "answer"}}}}
	for name, value := range map[string]any{"chat": convertMessagesToOpenAI(nil, messages), "anthropic": convertMessagesToAnthropic(Model{}, messages)} {
		b, err := json.Marshal(value, json.Deterministic(true))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "secret-ciphertext") {
			t.Fatalf("%s leaks opaque state", name)
		}
	}
}

// The content filter stopping an answer is the provider's judgment of
// what was asked: a refusal, delivered as an answer with its usage —
// which ValidateOutput reports as ErrRefused for a structured call — and
// never a stream failure. The output budget running out stays
// truncation. A call the filter cut off mid-JSON stays unexecutable.
func TestResponsesContentFilterIsARefusal(t *testing.T) {
	for _, tc := range []struct {
		name, reason, output string
		want                 StopReason
	}{
		{"filtered", "content_filter", `{"type":"message","id":"m1","role":"assistant","content":[{"type":"output_text","text":"{\"title\":"}]}`, StopReasonRefusal},
		{"filtered tool call", "content_filter", `{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup","arguments":"{\"query\":"}`, StopReasonRefusal},
		{"exhausted", "max_output_tokens", `{"type":"message","id":"m1","role":"assistant","content":[{"type":"output_text","text":"{\"title\":"}]}`, StopReasonMaxTokens},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := `data: {"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"` + tc.reason + `"},"output":[` + tc.output + `],"usage":{"input_tokens":3,"output_tokens":7,"total_tokens":10}}}` + "\n"
			m := runStream(t, processResponsesStream, Model{}, stream)
			if m.StopReason != tc.want || m.Usage.Output != 7 {
				t.Fatalf("message=%+v", m)
			}
			if call, ok := m.Content[0].(ToolCall); ok && call.Arguments != nil {
				t.Fatalf("a cut-off call has arguments: %+v", call)
			}
			err := ValidateOutput(m, GenerateSchema(outputFixture{}))
			if refused := errors.Is(err, ErrRefused); refused != (tc.want == StopReasonRefusal) || err == nil {
				t.Fatalf("ValidateOutput = %v", err)
			}
		})
	}
}

func TestResponsesIncompleteToolArgumentsRemainUnexecutable(t *testing.T) {
	stream := strings.Join([]string{
		`data: {"type":"response.output_item.added","item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup"}}`,
		`data: {"type":"response.output_item.done","item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup","arguments":"{\"query\":"}}`,
		`data: {"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output":[{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup","arguments":"{\"query\":"}],"usage":{"input_tokens":3,"output_tokens":7,"total_tokens":10}}}`,
		"",
	}, "\n")
	m := runStream(t, processResponsesStream, Model{}, stream)
	if m.StopReason != StopReasonMaxTokens || m.Usage.Output != 7 {
		t.Fatalf("message=%+v", m)
	}
	if len(m.Content) != 1 {
		t.Fatalf("content=%v", m.Content)
	}
	call, ok := m.Content[0].(ToolCall)
	if !ok || call.Arguments != nil || call.ID != "call_1" {
		t.Fatalf("call=%+v", call)
	}
}

func TestResponsesCapabilitySnapshotsAndTemperature(t *testing.T) {
	for _, id := range []string{"gpt-5.6", "gpt-5.6-sol", "gpt-5.6-sol-2026-08-01", "gpt-5.4-mini"} {
		m := Model{ID: id, API: APIOpenAIResponses}
		if !m.SupportsToolChoice() || !m.SupportsThinkingLevel(ThinkingOff) {
			t.Errorf("%s missing documented capability", id)
		}
	}
	// A family OpenAI has shut down, or scheduled to, is gone, snapshots
	// included: https://developers.openai.com/api/docs/deprecations
	// GPT-5.2 Pro and 5.4 Pro have no structured outputs, and GPT-5.5 Pro
	// doesn't stream, so neither can serve a request this adapter makes;
	// chat-latest names whatever ChatGPT runs this week.
	for _, id := range []string{"text-embedding-3-small", "gpt-5.6-unknown", "gpt-5.6-sol-made-up",
		"gpt-5.2-pro", "gpt-5.4-pro", "gpt-5.5-pro", "gpt-5.5-pro-2026-04-23", "o3-pro", "o3-pro-2025-06-10", "chat-latest",
		"gpt-4.1-nano", "gpt-4.1-nano-2025-04-14", "o1", "o1-2024-12-17", "o3-mini", "o3-mini-2025-01-31", "o4-mini", "o4-mini-2025-04-16",
		"gpt-5", "gpt-5-2025-08-07", "gpt-5-mini", "gpt-5-nano", "gpt-5-pro", "gpt-5-pro-2025-10-06", "o3", "o3-2025-04-16",
		"gpt-4o", "gpt-4o-2024-08-06", "gpt-4o-mini", "gpt-4.1", "gpt-4.1-mini-2025-04-14", "gpt-5.1", "gpt-5.3-codex", "gpt-5.4-nano"} {
		m := Model{ID: id, API: APIOpenAIResponses}
		if m.SupportsToolChoice() || m.SupportsThinkingLevel(ThinkingOff) {
			t.Errorf("%s invented capability", id)
		}
	}
	temp := 0.5
	if _, err := convertToResponsesRequest(Model{ID: "gpt-6-astra"}, Request{}, StreamOptions{Temperature: &temp}); err == nil {
		t.Fatal("Astra sampling accepted")
	}
	if _, err := convertToResponsesRequest(Model{ID: "gpt-5.2"}, Request{}, StreamOptions{ThinkingLevel: ThinkingHigh, Temperature: &temp}); err == nil {
		t.Fatal("reasoning sampling accepted")
	}
	// With its reasoning off, a family that can stop reasoning samples.
	if req, err := convertToResponsesRequest(Model{ID: "gpt-5.2"}, Request{}, StreamOptions{ThinkingLevel: ThinkingOff, Temperature: &temp}); err != nil || req.Temperature == nil || *req.Temperature != temp {
		t.Fatalf("sampling with reasoning off: %+v, %v", req.Temperature, err)
	}
}

func TestResponsesLocalValidationIsNotRetryable(t *testing.T) {
	_, err := streamOpenAIResponses(context.Background(), Model{ID: "gpt-6-astra"}, Request{}, StreamOptions{ThinkingLevel: ThinkingOff})
	retry, ok := err.(*retryableError)
	if !ok || retry.retryable {
		t.Fatalf("local validation can retry: %T %v", err, err)
	}
	if _, err := convertToResponsesRequest(Model{ID: "unsupported"}, Request{ToolChoice: "answer"}, StreamOptions{}); err == nil {
		t.Fatal("unknown forced-tool capability accepted")
	}
}

// GPT-6.1 Sol, both GPT-6.2 models and GPT-6.3 Astra always reason,
// like Astra, taking low through max; Terra takes none through max. The
// 6.2 pages say only that the API rejects none, so their levels are the
// API's own answer (2026-11-17): "Supported values are: 'low', 'medium',
// 'high', 'xhigh', and 'max'." The 6.3 Astra page names the five itself.
// Persistent reasoning, the 6.3 Astra beta, is no effort: the API refuses
// "persistent" there, and the adapter has no level that sends it.
// https://developers.openai.com/api/docs/models/gpt-6.1-sol
// https://developers.openai.com/api/docs/models/gpt-6.1-terra
// https://developers.openai.com/api/docs/models/gpt-6.2-astra
// https://developers.openai.com/api/docs/models/gpt-6.2-sol
// https://developers.openai.com/api/docs/models/gpt-6.3-astra
func TestResponsesGPT61Through63(t *testing.T) {
	for _, tc := range []struct {
		id      string
		offOK   bool
		efforts []ThinkingLevel
	}{
		{"gpt-6.1-sol", false, []ThinkingLevel{ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingXHigh, ThinkingMax}},
		{"gpt-6.1-terra", true, []ThinkingLevel{ThinkingOff, ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingXHigh, ThinkingMax}},
		{"gpt-6.2-astra", false, []ThinkingLevel{ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingXHigh, ThinkingMax}},
		{"gpt-6.2-sol", false, []ThinkingLevel{ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingXHigh, ThinkingMax}},
		{"gpt-6.3-astra", false, []ThinkingLevel{ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingXHigh, ThinkingMax}},
	} {
		t.Run(tc.id, func(t *testing.T) {
			model := Model{ID: tc.id, API: APIOpenAIResponses}
			if got, want := model.ThinkingLevels(), append([]ThinkingLevel{""}, tc.efforts...); !slices.Equal(got, want) {
				t.Errorf("levels = %v, want %v", got, want)
			}
			for _, level := range tc.efforts {
				req, err := convertToResponsesRequest(model, Request{}, StreamOptions{ThinkingLevel: level})
				if err != nil {
					t.Errorf("%s: %v", level, err)
					continue
				}
				want := string(level)
				if level == ThinkingOff {
					want = "none"
				}
				if req.Reasoning == nil || req.Reasoning.Effort != want {
					t.Errorf("%s: reasoning = %+v, want %s", level, req.Reasoning, want)
				}
			}
			if model.SupportsThinkingLevel(ThinkingOff) != tc.offOK {
				t.Errorf("off supported = %v, want %v", !tc.offOK, tc.offOK)
			}
			if !model.SupportsStructuredOutput() || !model.SupportsToolChoice() {
				t.Error("missing documented structured output or tool choice")
			}
			if !(Model{ID: tc.id, API: APIOpenAICompletions}).SupportsStructuredOutput() {
				t.Error("completions structured output missing")
			}
		})
	}
}

func TestResponsesGPT6SolAndLuna(t *testing.T) {
	for _, id := range []string{"gpt-6-sol", "gpt-6-luna"} {
		t.Run(id, func(t *testing.T) {
			model := Model{ID: id, API: APIOpenAIResponses}
			for _, level := range []ThinkingLevel{ThinkingOff, ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingXHigh, ThinkingMax} {
				req, err := convertToResponsesRequest(model, Request{}, StreamOptions{ThinkingLevel: level})
				if err != nil {
					t.Errorf("%s: %v", level, err)
					continue
				}
				want := string(level)
				if level == ThinkingOff {
					want = "none"
				}
				if req.Reasoning == nil || req.Reasoning.Effort != want {
					t.Errorf("%s: reasoning = %+v, want %s", level, req.Reasoning, want)
				}
			}
			if _, err := convertToResponsesRequest(model, Request{ToolChoice: "answer"}, StreamOptions{ThinkingLevel: ThinkingOff}); err != nil {
				t.Errorf("forced tool with thinking off: %v", err)
			}
			if model.SupportsThinkingLevel(ThinkingMinimal) {
				t.Error("unsupported minimal effort accepted")
			}
		})
	}
}

// The GPT-5 families the GPT-6 tests leave out, at the efforts each page
// states, none through xhigh, on both generation endpoints:
// https://developers.openai.com/api/docs/models/gpt-5.2
// https://developers.openai.com/api/docs/models/gpt-5.4
// https://developers.openai.com/api/docs/models/gpt-5.4-mini
// https://developers.openai.com/api/docs/models/gpt-5.5
func TestResponsesGPT5Families(t *testing.T) {
	efforts := []ThinkingLevel{"", ThinkingOff, ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingXHigh}
	for _, id := range []string{"gpt-5.2", "gpt-5.2-2025-12-11", "gpt-5.4", "gpt-5.4-mini", "gpt-5.4-mini-2026-03-17", "gpt-5.5"} {
		t.Run(id, func(t *testing.T) {
			model := Model{ID: id, API: APIOpenAIResponses}
			if got := model.ThinkingLevels(); !slices.Equal(got, efforts) {
				t.Errorf("levels = %v, want %v", got, efforts)
			}
			if !model.SupportsStructuredOutput() || !model.SupportsToolChoice() {
				t.Error("missing documented structured output or tool choice")
			}
			completions := Model{ID: id, API: APIOpenAICompletions}
			if !completions.SupportsStructuredOutput() || !completions.SupportsToolChoice() {
				t.Error("missing structured output or tool choice on Chat Completions")
			}
			if _, err := convertToOpenAIRequest(completions, Request{}, StreamOptions{}); err != nil {
				t.Errorf("completions request refused: %v", err)
			}
		})
	}
}

// Every GPT-5.6 and GPT-6 model's Chat Completions endpoint takes function
// calls only with reasoning off, and the adapter sends no reasoning
// setting there, so each runs at its default: always reasoning, or medium
// for the ones that can stop. None of them takes tools on Chat Completions.
// The API says so in its refusal, which every one of them gave a call with
// a tool and no reasoning_effort (probed 2026-12-21, GPT-5.5, 5.4, 5.4 mini
// and 5.2 answering the same call): "Function tools with reasoning_effort
// are not supported for gpt-6-sol in /v1/chat/completions. To use function
// tools, use /v1/responses or set reasoning_effort to 'none'".
// https://developers.openai.com/api/docs/models/gpt-6-sol
// https://developers.openai.com/api/docs/models/gpt-6.1-terra
// https://developers.openai.com/api/docs/guides/latest-model/gpt-6.2-astra#migration-quickstart
func TestChatCompletionsToolsOnGPT56AndGPT6(t *testing.T) {
	tools := Request{Tools: []Tool{{Name: "lookup", Parameters: struct{}{}}}}
	for id, toolsOK := range map[string]bool{
		"gpt-5.6": false, "gpt-5.6-sol": false, "gpt-5.6-terra": false, "gpt-5.6-luna": false,
		"gpt-6-sol": false, "gpt-6-luna": false, "gpt-6.1-terra": false,
		"gpt-6-astra": false, "gpt-6.1-sol": false, "gpt-6.2-astra": false, "gpt-6.2-sol": false, "gpt-6.2-sol-2026-11-17": false, "gpt-6.3-astra": false,
		"gpt-5.5": true, "gpt-5.4": true, "gpt-5.4-mini": true, "gpt-5.2": true, "some-compatible-model": true,
	} {
		model := Model{ID: id, API: APIOpenAICompletions}
		if got := model.SupportsToolChoice(); got != toolsOK {
			t.Errorf("%s: tool choice = %v, want %v", id, got, toolsOK)
		}
		if _, err := convertToOpenAIRequest(model, tools, StreamOptions{}); (err == nil) != toolsOK {
			t.Errorf("%s: request with tools error = %v, want error %v", id, err, !toolsOK)
		}
		if _, err := convertToOpenAIRequest(model, Request{}, StreamOptions{}); err != nil {
			t.Errorf("%s: request without tools refused: %v", id, err)
		}
	}
}
