package llm

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
)

// SupportsToolChoice reports whether the adapter permits forcing a named
// tool on this model. It describes known adapter restrictions, not provider
// availability. Except on Haiku 5.5, Anthropic requests also need ThinkingOff
// when forcing tools.
func (m Model) SupportsToolChoice() bool {
	switch m.API {
	case APIAnthropicMessages:
		return !modelRejectsForcedTools(m.ID)
	case APIOpenAIResponses, APIBedrockResponses:
		return len(responsesEfforts(m)) > 0
	case APIOpenAICompletions:
		// Chat Completions serves compatible endpoints whose models this
		// package doesn't know, but no tools to a GPT-5.6 or GPT-6 model,
		// which reasons by default.
		family, _ := openAIFamily(m.ID)
		return !family.completionsNoTools
	case APIGoogleGenerateContent:
		return googleModelKnown(m.ID)
	default:
		return false
	}
}

var anthropicSnapshotSuffix = regexp.MustCompile(`-\d{8}$`)

// anthropicModels are the Anthropic families the package declares,
// without dated snapshots; openAIModels, bedrockModels and googleModels
// hold the others'.
// Each takes native JSON-schema output, which is also what the package
// declares a model by. A family leaves its table, snapshots and all, once
// its provider schedules its shutdown or withdraws it from new keys, and
// a model open only to verified organizations or invited programs stays
// out. Sources: the providers' structured-output guides linked in
// specs/pkg-llm.md, and
// https://platform.claude.com/docs/en/about-claude/model-deprecations,
// whose retirements the Models API dates too (retires_at): Sonnet 4.5
// and Opus 4.5 left on 2026-11-30, their retirements dated that day and
// 2027-01-22. Mythos 5, 5.1 and 5.2 are open only to organizations
// Anthropic verifies, and Mythos Preview, deprecated on 2026-06-09, only
// to Project Glasswing; the Fable models share their cards and request
// shapes.
var anthropicModels = []string{
	"claude-opus-4-6", "claude-opus-4-7", "claude-opus-4-8", "claude-opus-5", "claude-opus-5-5", "claude-opus-5-6",
	"claude-sonnet-4-6", "claude-sonnet-5", "claude-sonnet-5-5", "claude-sonnet-5-6", "claude-haiku-4-5", "claude-haiku-5-5",
	"claude-fable-5", "claude-fable-5-1", "claude-fable-5-2",
}

// DeclaredModels lists, sorted, the model families the package declares
// for api: the ids SupportsStructuredOutput accepts, without the dated
// snapshots it also accepts; on Z.ai's and OpenRouter's, where the package
// claims no structured output, the models declared there
// (compatibleModels). Provider listings name models this package cannot
// drive, so a host that offers "any declared model" — and has to price,
// or otherwise serve, each one — walks this rather than the provider's
// list.
func DeclaredModels(api API) []string {
	var ids []string
	switch api {
	case APIAnthropicMessages:
		ids = slices.Clone(anthropicModels)
	case APIOpenAIResponses, APIOpenAICompletions:
		ids = slices.Collect(maps.Keys(openAIModels))
	case APIBedrockResponses:
		ids = slices.Collect(maps.Keys(bedrockModels))
	case APIZaiMessages, APIOpenRouterMessages:
		ids = slices.Collect(maps.Keys(compatibleModels[api]))
	case APIGoogleGenerateContent:
		ids = slices.Collect(maps.Keys(googleModels))
	}
	slices.Sort(ids)
	return ids
}

// SupportsStructuredOutput reports documented native JSON-schema output
// support, independently of forced tool execution and thinking settings.
// Z.ai documents none on its Messages API, and the package has proven none
// on OpenRouter's, whose support is each host's, so no model on either
// claims it — which is also what keeps them out of llmproxy's tiers.
func (m Model) SupportsStructuredOutput() bool {
	switch m.API {
	case APIGoogleGenerateContent:
		return googleModelKnown(m.ID)
	case APIAnthropicMessages:
		return slices.Contains(anthropicModels, anthropicSnapshotSuffix.ReplaceAllString(m.ID, ""))
	case APIOpenAIResponses, APIOpenAICompletions:
		_, ok := openAIFamily(m.ID)
		return ok
	case APIBedrockResponses:
		return bedrockModelKnown(m.ID)
	}
	return false
}

func structuredRequestSchema(model Model, schema *Schema) (jsonObject, error) {
	if !model.SupportsStructuredOutput() {
		return nil, fmt.Errorf("llm: model %s has no documented native structured-output capability", model.ID)
	}
	return outputSchema(schema, model.API)
}
