package llm

import (
	"context"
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

// No adapter streams Z.ai's API: a Model on it is a declaration, and a
// call refuses it before anything is sent.
func TestZaiIsNotStreamed(t *testing.T) {
	_, err := Stream(context.Background(), Model{ID: "glm-5.4", API: APIZaiMessages, BaseURL: "http://127.0.0.1:1", APIKey: "k"}, Request{}, StreamOptions{})
	if err == nil || !strings.Contains(err.Error(), "unsupported API") {
		t.Errorf("Stream = %v, want the unsupported API refused", err)
	}
}
