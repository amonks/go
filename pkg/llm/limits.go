package llm

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// outputLimit resolves the output cap a request sends: MaxTokens when
// the caller named one, the model's ceiling when it asked for MaxOutput,
// else the model's ceiling if known and 0 — no cap, the provider's own
// default — if not. Naming a number and asking for the ceiling at once
// is a contradiction. The Responses-style APIs (OpenAI's, and Bedrock's
// copy of it) choose their own limit when none is published; APIs
// without that contract still require a known ceiling.
func (opts StreamOptions) outputLimit(model Model) (int, error) {
	switch {
	case opts.MaxTokens != nil && opts.MaxOutput:
		return 0, errors.New("llm: MaxTokens and MaxOutput are exclusive")
	case opts.MaxTokens != nil:
		return *opts.MaxTokens, nil
	case opts.MaxOutput && model.MaxTokens == 0 && model.API != APIOpenAIResponses && model.API != APIOpenAICompletions && model.API != APIBedrockResponses:
		return 0, fmt.Errorf("llm: MaxOutput asked of %s, whose output ceiling is unknown", model.ID)
	default:
		return model.MaxTokens, nil
	}
}

// Limits is what a provider publishes about a model's size: the
// context window and the output ceiling, in tokens.
type Limits struct {
	ContextWindow int
	MaxTokens     int
}

// ContextWindow is the context window, in tokens, of a model the package
// declares on api with its window — Bedrock's and OpenRouter's — and false
// for any other. llmproxy's pass-throughs bound a request's size by it, and
// a harness that doesn't know the model is told it.
func ContextWindow(api API, id string) (int, bool) {
	if api == APIBedrockResponses {
		m, ok := bedrockModels[id]
		return m.window, ok
	}
	c, ok := Model{API: api, ID: id}.openRouter()
	return c.window, ok
}

// ModelLimits asks the provider for the model's published limits, so
// that Model.ContextWindow and Model.MaxTokens can carry the provider's
// figures rather than ones kept by hand. Anthropic and Google expose these
// in their Models APIs; the OpenAI-style APIs publish no
// per-model output ceiling, and their max_tokens is optional anyway, so
// for them this reports ErrNoLimits and the request omits the field.
// Bedrock's control plane publishes no limits either — its model cards
// alone state them — and its Responses API takes the same optional
// max_output_tokens, so it reports ErrNoLimits too. The Messages API
// requires the ceiling, so OpenRouter's models carry theirs in their
// declarations.
func ModelLimits(ctx context.Context, model Model) (Limits, error) {
	if model.API == APIGoogleGenerateContent {
		return googleModelLimits(ctx, model)
	}
	if model.API == APIOpenRouterMessages {
		m, ok := model.openRouter()
		if !ok {
			return Limits{}, fmt.Errorf("model limits: %s: %w", model.ID, ErrModelNotFound)
		}
		return Limits{ContextWindow: m.window, MaxTokens: m.output}, nil
	}
	if model.API != APIAnthropicMessages {
		return Limits{}, ErrNoLimits
	}
	baseURL := model.BaseURL
	if baseURL == "" {
		baseURL = "https://api.anthropic.com"
	}
	req, err := http.NewRequestWithContext(ctx, "GET", baseURL+"/v1/models/"+model.ID, nil)
	if err != nil {
		return Limits{}, err
	}
	req.Header.Set("anthropic-version", anthropicAPIVersion)
	if model.APIKey != "" {
		req.Header.Set("x-api-key", model.APIKey)
	}
	// The 30s timeout bounds the metadata GET; unlike a completion
	// stream, it has no business taking long. The client is built per
	// call so it sees the Transport the host installed after init.
	resp, err := newHTTPClient(30 * time.Second).Do(req)
	if err != nil {
		return Limits{}, fmt.Errorf("model limits: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return Limits{}, fmt.Errorf("model limits: %s: %w", model.ID, ErrModelNotFound)
	}
	if resp.StatusCode != http.StatusOK {
		return Limits{}, fmt.Errorf("model limits: anthropic API error (status %d): %s", resp.StatusCode, readErrorBody(resp.Body))
	}
	// One model's entry, which is a line of JSON.
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Limits{}, fmt.Errorf("model limits: %w", err)
	}
	var out struct {
		MaxInputTokens int `json:"max_input_tokens"`
		MaxTokens      int `json:"max_tokens"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return Limits{}, fmt.Errorf("model limits: decode: %w", err)
	}
	if out.MaxTokens == 0 {
		return Limits{}, fmt.Errorf("model limits: %s publishes no max_tokens", model.ID)
	}
	return Limits{ContextWindow: out.MaxInputTokens, MaxTokens: out.MaxTokens}, nil
}

// ErrModelNotFound reports a model the provider does not recognize or expose.
var ErrModelNotFound = errors.New("llm: model not found")

// ErrNoLimits reports a provider that publishes no per-model limits.
var ErrNoLimits = errors.New("llm: provider publishes no model limits")
