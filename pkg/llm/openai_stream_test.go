package llm

import (
	"strings"
	"testing"
)

func TestProcessOpenAIStream_ReportsCachedTokens(t *testing.T) {
	stream := strings.Join([]string{
		"data: {\"choices\":[{\"delta\":{\"content\":\"hello\"},\"finish_reason\":\"stop\",\"index\":0}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5,\"total_tokens\":15,\"prompt_tokens_details\":{\"cached_tokens\":7}}}",
		"data: [DONE]",
		"",
	}, "\n")

	model := Model{ID: "gpt-5.2", API: APIOpenAICompletions, Provider: "test"}
	msg := runStream(t, processOpenAIStream, model, stream)
	if msg.Usage.CacheRead != 7 {
		t.Fatalf("Usage.CacheRead=%d, want %d", msg.Usage.CacheRead, 7)
	}
}
