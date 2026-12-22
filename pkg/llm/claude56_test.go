package llm

import (
	"encoding/json/v2"
	"strings"
	"testing"
)

// Claude 5.6 thinks unconditionally on both models — Sonnet 5.6 drops
// Sonnet 5.5's between_tools as well as disabled — refuses forced tools,
// takes every effort through max, returns its notes between tool calls
// as thinking blocks that are empty unless a display is asked for, and
// runs the history-editing check on every account, so every request
// asks for summaries and drops stale blocks rather than failing on them:
// https://platform.claude.com/docs/en/models/opus-5-6/migration-guide
// https://platform.claude.com/docs/en/models/sonnet-5-6/migration-guide
func TestClaude56Requests(t *testing.T) {
	for _, id := range []string{"claude-opus-5-6", "claude-sonnet-5-6"} {
		t.Run(id, func(t *testing.T) {
			model := Model{ID: id, API: APIAnthropicMessages, MaxTokens: 128000}
			if !model.SupportsStructuredOutput() {
				t.Error("native structured output must be declared")
			}
			if model.SupportsToolChoice() {
				t.Error("forced tools must not be advertised")
			}
			if model.SupportsThinkingLevel(ThinkingOff) {
				t.Error("thinking cannot be turned off")
			}
			for _, tt := range []struct {
				level  ThinkingLevel
				effort string
			}{
				{"", ""},
				{ThinkingOff, ""},
				{ThinkingMinimal, "low"},
				{ThinkingLow, "low"},
				{ThinkingMedium, "medium"},
				{ThinkingHigh, "high"},
				{ThinkingXHigh, "xhigh"},
				{ThinkingMax, "max"},
			} {
				if tt.level != ThinkingOff && !model.SupportsThinkingLevel(tt.level) {
					t.Errorf("thinking level %q must be supported", tt.level)
				}
				req, err := convertToAnthropicRequest(model, Request{}, StreamOptions{ThinkingLevel: tt.level})
				if err != nil {
					t.Fatal(err)
				}
				b, _ := json.Marshal(req.Thinking)
				if want := `{"type":"adaptive","display":"summarized","block_binding":{"prefix_mismatch_behavior":"drop_block"}}`; string(b) != want {
					t.Errorf("%q: thinking = %s, want %s", tt.level, b, want)
				}
				effort := ""
				if req.OutputConfig != nil {
					effort = req.OutputConfig.Effort
				}
				if effort != tt.effort {
					t.Errorf("%q: effort = %q, want %q", tt.level, effort, tt.effort)
				}
				if req.Temperature != nil {
					t.Errorf("%q: sampling sent", tt.level)
				}
				if _, err := convertToAnthropicRequest(model, Request{ToolChoice: "answer"}, StreamOptions{ThinkingLevel: tt.level}); err == nil {
					t.Errorf("forced tool accepted at %q", tt.level)
				}
			}
			req, err := convertToAnthropicRequest(model, Request{OutputSchema: GenerateSchema(outputFixture{})}, StreamOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if req.OutputConfig == nil || req.OutputConfig.Format == nil || req.ToolChoice != nil {
				t.Errorf("structured answer = %+v, tool choice %+v", req.OutputConfig, req.ToolChoice)
			}
		})
	}
}

// Claude 5.6's signed thinking replays to the model, provider, and
// endpoint that produced it, and nowhere else. Opus 5.6 could read
// Sonnet 5.6's blocks, though not the reverse, and no earlier model
// reads either's; the package keeps its one rule rather than track the
// pairs, so a conversation moved from Sonnet 5.6 to Opus 5.6 re-thinks
// what it could have kept.
func TestClaude56ThinkingReplay(t *testing.T) {
	for _, id := range []string{"claude-opus-5-6", "claude-sonnet-5-6"} {
		t.Run(id, func(t *testing.T) {
			testClaude55ThinkingReplay(t, id)
		})
	}
}

// With a schema, Claude 5.6 can end a 200 with schema_enforcement_failed
// when its output never matched. Its text may even validate; it is
// still no answer, and the failure says which reason ended it, so the
// ledger and Logs can tell it from other unrecognized stops. The
// callers run no tool call from such a turn: agents fails a turn on an
// unrecognized stop, and llmproxy reads a tool turn only from tool_use.
func TestSchemaEnforcementFailedIsNoAnswer(t *testing.T) {
	model := Model{ID: "claude-opus-5-6", API: APIAnthropicMessages, Provider: "anthropic", MaxTokens: 128000}
	answer := func(stop string) AssistantMessage {
		return runStream(t, processAnthropicStream, model, strings.Join([]string{
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"{\"title\":\"A\",\"kind\":\"movie\",\"tags\":[]}"}}`,
			`data: {"type":"content_block_stop","index":0}`,
			`data: {"type":"message_delta","delta":{"stop_reason":"` + stop + `"}}`,
			`data: {"type":"message_stop"}`, ""}, "\n"))
	}
	schema := GenerateSchema(outputFixture{})
	if err := ValidateOutput(answer("end_turn"), schema); err != nil {
		t.Fatalf("the text must validate when the answer ended: %v", err)
	}
	msg := answer("schema_enforcement_failed")
	if msg.StopReason != StopReasonError {
		t.Fatalf("stop = %q", msg.StopReason)
	}
	err := ValidateOutput(msg, schema)
	if err == nil {
		t.Fatal("an answer that failed schema enforcement validated")
	}
	if !strings.Contains(err.Error(), `"schema_enforcement_failed"`) {
		t.Errorf("err = %v, want the provider's reason named", err)
	}
}
