package llm

import (
	"fmt"
	"regexp"
	"slices"
)

var openAISnapshotSuffix = regexp.MustCompile(`-\d{4}-\d{2}-\d{2}$`)

// openAIModel is one declared OpenAI family: the reasoning efforts its
// model page documents and whether Chat Completions refuses it tools.
// The facts sit in one declaration, as googleModel's do, so a family
// can't be declared in one table and missing from another.
type openAIModel struct {
	efforts []string
	// Every GPT-5.6 and GPT-6 model's Chat Completions endpoint takes
	// function calls only with reasoning off, and the Completions adapter
	// sends no reasoning setting, so each runs at its default — always
	// reasoning, or medium for the ones that can stop — and takes no tools
	// there. GPT-6 Sol's and Luna's pages say so ("Chat Completions
	// supports function calling only with reasoning_effort set to none"),
	// GPT-6.1 Terra's and the GPT-6.2 guide that tool calling requires
	// Responses, and the API refuses the rest, GPT-5.6's and GPT-6.3
	// Astra's included: "Function tools with reasoning_effort are not
	// supported ... use /v1/responses or set reasoning_effort to 'none'".
	// GPT-5.5 defaults to medium too, but takes tools there.
	completionsNoTools bool
}

var (
	openAINoneToXH  = []string{"none", "low", "medium", "high", "xhigh"}
	openAINoneToMax = []string{"none", "low", "medium", "high", "xhigh", "max"}
	openAILowToMax  = []string{"low", "medium", "high", "xhigh", "max"}
)

// openAIModels records documented request capabilities, not account access.
// Model retrieval exposes no capability metadata, so unknown names cannot
// promise any explicit effort setting; the provider may still take its default.
// Sources: https://developers.openai.com/api/docs/models/{model}
// A family leaves the table, snapshots and all, once OpenAI schedules its
// shutdown (https://developers.openai.com/api/docs/deprecations, and each
// entry's shutdown_date in the Models API): GPT-4o, 4o mini, 4.1 and 4.1
// mini, GPT-5, 5 mini, 5 nano, 5 Pro and 5.1, GPT-5.3-Codex, GPT-5.4 nano
// and o3 left on 2026-11-30, their shutdowns dated from 2026-12-11 to
// 2027-04-01. Every family declared takes both generation endpoints. The
// gpt-5.6 alias routes to gpt-5.6-sol and takes its parameters.
var openAIModels = map[string]openAIModel{
	"gpt-5.2":       {efforts: openAINoneToXH},
	"gpt-5.4":       {efforts: openAINoneToXH},
	"gpt-5.4-mini":  {efforts: openAINoneToXH},
	"gpt-5.5":       {efforts: openAINoneToXH},
	"gpt-5.6":       {efforts: openAINoneToMax, completionsNoTools: true},
	"gpt-5.6-sol":   {efforts: openAINoneToMax, completionsNoTools: true},
	"gpt-5.6-terra": {efforts: openAINoneToMax, completionsNoTools: true},
	"gpt-5.6-luna":  {efforts: openAINoneToMax, completionsNoTools: true},
	"gpt-6-sol":     {efforts: openAINoneToMax, completionsNoTools: true},
	"gpt-6-luna":    {efforts: openAINoneToMax, completionsNoTools: true},
	"gpt-6.1-terra": {efforts: openAINoneToMax, completionsNoTools: true},
	"gpt-6-astra":   {efforts: openAILowToMax, completionsNoTools: true},
	"gpt-6.1-sol":   {efforts: openAILowToMax, completionsNoTools: true},
	"gpt-6.2-astra": {efforts: openAILowToMax, completionsNoTools: true},
	"gpt-6.2-sol":   {efforts: openAILowToMax, completionsNoTools: true},
	"gpt-6.3-astra": {efforts: openAILowToMax, completionsNoTools: true},
}

// openAIFamily resolves a model id, dated snapshot or not, to its declared
// family.
func openAIFamily(id string) (openAIModel, bool) {
	m, ok := openAIModels[openAISnapshotSuffix.ReplaceAllString(id, "")]
	return m, ok
}

// responsesEfforts are the reasoning efforts a Responses model documents,
// from the declarations of the API it is called through.
func responsesEfforts(m Model) []string {
	if m.API == APIBedrockResponses {
		return bedrockModels[m.ID].efforts
	}
	family, _ := openAIFamily(m.ID)
	return family.efforts
}

// responsesVendor names whose Responses API a model is called through,
// for the errors the shared adapter returns.
func responsesVendor(api API) string {
	if api == APIBedrockResponses {
		return "Bedrock"
	}
	return "OpenAI"
}

func responsesReasoningEffort(m Model, level ThinkingLevel) (string, error) {
	if level == "" {
		return "", nil
	}
	supported := responsesEfforts(m)
	effort := string(level)
	if level == ThinkingOff {
		effort = "none"
	}
	if !slices.Contains(supported, effort) {
		return "", fmt.Errorf("%s model %s does not support thinking level %q", responsesVendor(m.API), m.ID, level)
	}
	return effort, nil
}

// SupportsThinkingLevel reports whether an adapter can honor the requested
// setting. An empty level always leaves the provider's default in charge.
// Unknown OpenAI, Bedrock, Z.ai and OpenRouter model names cannot promise explicit
// reasoning settings.
// Manual Anthropic budgets must fit MaxTokens when that ceiling is known.
func (m Model) SupportsThinkingLevel(level ThinkingLevel) bool {
	if level == "" {
		return true
	}
	switch m.API {
	case APIGoogleGenerateContent:
		_, err := googleThinking(m.ID, level)
		return err == nil
	case APIOpenAIResponses, APIBedrockResponses:
		_, err := responsesReasoningEffort(m, level)
		return err == nil
	case APIZaiMessages, APIOpenRouterMessages:
		c, _ := m.compatible()
		return c.takes(level)
	case APIAnthropicMessages:
		return anthropicTakesLevel(m, level)
	default:
		return false
	}
}

// Every declared family reasons, and takes sampling settings only with
// its reasoning set to none — which no declared Bedrock model has.
func responsesSupportsTemperature(m Model, effort string) bool {
	return effort == "none" && slices.Contains(responsesEfforts(m), "none")
}

// AllThinkingLevels are the levels there are, least to most. No model takes
// every one.
var AllThinkingLevels = []ThinkingLevel{ThinkingOff, ThinkingMinimal, ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingXHigh, ThinkingMax}

// ThinkingLevels lists the settings the adapter can honor, including the
// empty setting that leaves the provider's default in charge.
func (m Model) ThinkingLevels() []ThinkingLevel {
	levels := []ThinkingLevel{""}
	for _, level := range AllThinkingLevels {
		if m.SupportsThinkingLevel(level) {
			levels = append(levels, level)
		}
	}
	return levels
}

// ThinkingLevelServedAs is the level the model answers a request for
// level at: level itself, unless its provider documents serving it as
// another — GLM-5.2's page maps low and medium to high, xhigh to max,
// and minimal to off. The request is still valid (SupportsThinkingLevel),
// so a validator takes every level; a choice of levels offers those
// served as themselves, since the others are the same choice twice.
func (m Model) ThinkingLevelServedAs(level ThinkingLevel) ThinkingLevel {
	c, _ := m.compatible()
	if as, ok := c.servedAs[level]; ok {
		return as
	}
	return level
}
