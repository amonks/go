// Package llm provides the core LLM abstraction for streaming completions.
//
// This package implements unified message types, streaming via channels,
// tool schema generation, and provider implementations for Anthropic, OpenAI,
// Amazon Bedrock, and Google Gemini.
package llm

import (
	"encoding/json/jsontext"
	"time"

	"monks.co/pkg/lenientjson"
)

// API represents the API style used by a provider.
type API string

const (
	// APIAnthropicMessages is the Anthropic Messages API.
	APIAnthropicMessages API = "anthropic-messages"
	// APIOpenAICompletions is the OpenAI Chat Completions API.
	APIOpenAICompletions API = "openai-completions"
	// APIOpenAIResponses is the OpenAI Responses API.
	APIOpenAIResponses API = "openai-responses"
	// APIBedrockResponses is Amazon Bedrock's OpenAI-compatible Responses
	// API on bedrock-runtime: the Responses wire, carrying the models
	// Bedrock serves, under their own declarations.
	APIBedrockResponses API = "bedrock-responses"
	// APIZaiMessages is Z.ai's Anthropic-compatible Messages API: the
	// Messages wire, carrying Z.ai's GLM models, under their own
	// declarations.
	APIZaiMessages API = "zai-messages"
	// APIOpenRouterMessages is OpenRouter's Anthropic-compatible Messages
	// API: the Messages wire, carrying other makers' models on hosts
	// OpenRouter chooses (RouteFor).
	APIOpenRouterMessages API = "openrouter-messages"
	// APIGoogleGenerateContent is the Gemini Developer API.
	APIGoogleGenerateContent API = "google-generate-content"
)

// StopReason indicates why generation stopped.
type StopReason string

const (
	// StopReasonEnd indicates natural completion.
	StopReasonEnd StopReason = "end"
	// StopReasonRefusal indicates a provider refusal.
	StopReasonRefusal StopReason = "refusal"
	// StopReasonToolUse indicates the model wants to call tools.
	StopReasonToolUse StopReason = "tool_use"
	// StopReasonMaxTokens indicates the output limit was reached.
	StopReasonMaxTokens StopReason = "max_tokens"
	// StopReasonError indicates an unrecoverable error occurred.
	StopReasonError StopReason = "error"
	// StopReasonAborted indicates generation was cancelled via context.
	StopReasonAborted StopReason = "aborted"
)

// Message is an interface implemented by all message types.
type Message interface {
	message()
}

// ContentBlock is an interface implemented by all content block types.
type ContentBlock interface {
	contentBlock()
}

// UserMessage represents user input to the model.
type UserMessage struct {
	Role      string         // "user"
	Content   []ContentBlock // Text and/or images
	Timestamp time.Time
}

func (UserMessage) message() {}

// AssistantMessage represents model output.
type AssistantMessage struct {
	Role         string         // "assistant"
	Content      []ContentBlock // Text, thinking, and/or tool calls
	Model        string         // Model ID used
	API          API            // Which API was used
	Provider     string         // Provider name
	Usage        Usage          // Token counts and costs
	StopReason   StopReason     // Why generation stopped
	ErrorMessage string         // Set when StopReason is "error"
	Timestamp    time.Time
	// ThinkingDropped counts replayed thinking blocks the provider
	// dropped from the request, because the conversation's prefix changed
	// since they were produced or they came from another model. Not
	// carried on the gateway wire: the gateway records it.
	ThinkingDropped int
	// Host is who served the call where the provider hands it to others,
	// as OpenRouter does, by its name for them; "" where the provider
	// serves it. Not carried on the gateway wire: the gateway records it.
	Host string
}

func (AssistantMessage) message() {}

// ToolResultMessage represents tool execution results returned to the model.
type ToolResultMessage struct {
	Role       string         // "toolResult"
	ToolCallID string         // Matches the ToolCall.ID
	ToolName   string         // Tool that was called
	Content    []ContentBlock // Text and/or images
	IsError    bool           // Whether the tool execution failed
	Timestamp  time.Time
}

func (ToolResultMessage) message() {}

// TextContent represents text content in a message.
type TextContent struct {
	// Message marks one provider assistant message boundary and its replay phase.
	// Other adapters ignore it while retaining Text.
	Message *MessageMetadata `json:"message,omitzero"`
	Type    string           // "text"
	Text    string
}

func (TextContent) contentBlock() {}

// MessageMetadata preserves provider message semantics for stateless replay.
// It applies only when the originating API, provider, endpoint, and model match.
type MessageMetadata struct {
	API      API    `json:"api"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	BaseURL  string `json:"base_url,omitempty"`
	Phase    string `json:"phase,omitempty"`
}

// ThinkingContent represents thinking/reasoning content from the model.
type ThinkingContent struct {
	Type     string // "thinking"
	Thinking string
}

func (ThinkingContent) contentBlock() {}

// OpaqueContent carries provider state without exposing it as text. Adapters
// replay it only for the originating API, provider, endpoint, and model.
// Data contains one provider item; callers must preserve it in conversation history.
type OpaqueContent struct {
	Type     string         `json:"type"`
	API      API            `json:"api"`
	Provider string         `json:"provider"`
	Model    string         `json:"model"`
	BaseURL  string         `json:"base_url,omitempty"`
	Data     jsontext.Value `json:"data"`
}

func (OpaqueContent) contentBlock() {}

// ImageContent represents an image in a message.
type ImageContent struct {
	Type     string // "image"
	Data     string // base64 encoded
	MimeType string
}

func (ImageContent) contentBlock() {}

// ToolCall represents a tool call from the model.
type ToolCall struct {
	Type      string         // "toolCall"
	ID        string         // Unique identifier
	Name      string         // Tool name
	Arguments map[string]any // Parsed arguments
}

func (ToolCall) contentBlock() {}

// Usage contains token counts and costs for a completion.
type Usage struct {
	Input      int // Uncached input tokens (cache reads and writes are separate buckets)
	Output     int // Output tokens
	CacheRead  int // Tokens read from cache
	CacheWrite int // Tokens written to cache
	Total      int // Total tokens
	Cost       UsageCost
	// ChargedUSD is what the provider says it charged for the call, nil
	// from one that states only tokens. OpenRouter states it: its hosts
	// charge different prices, so its tokens alone don't say.
	ChargedUSD *float64 `json:",omitzero"`
}

// UsageCost contains the monetary cost breakdown.
type UsageCost struct {
	Input      float64
	Output     float64
	CacheRead  float64
	CacheWrite float64
	Total      float64
}

// Cost contains pricing per million tokens.
type Cost struct {
	Input      float64 // $/million input tokens
	Output     float64 // $/million output tokens
	CacheRead  float64 // $/million cached input tokens
	CacheWrite float64 // $/million cache write tokens
}

// Model contains configuration for an LLM model.
// Note: APIKey is included here (not in the llm.md spec's Model type) because
// internal/llm needs the resolved key to make API calls. The public llm package
// handles key resolution from api-key-command before passing Model to Stream.
type Model struct {
	ID                     string   // e.g., "claude-sonnet-4-20250514"
	Name                   string   // Human-readable name
	API                    API      // Which API style to use
	Provider               string   // Provider name from config
	BaseURL                string   // API endpoint
	APIKey                 string   // API key (resolved from api-key-command by caller)
	ContextWindow          int      // Max context tokens
	MaxTokens              int      // The model's output ceiling; 0 when unknown (see ModelLimits)
	Reasoning              bool     // Supports thinking mode
	UseMaxCompletionTokens bool     // Use max_completion_tokens instead of max_tokens (for o1/o3/o4 models)
	InputTypes             []string // "text", "image"
	Cost                   Cost     // Pricing per million tokens
}

// Request contains the input for a completion.
type Request struct {
	System   []SystemBlock
	Messages []Message // UserMessage, AssistantMessage, or ToolResultMessage
	Tools    []Tool

	// OutputSchema requests a native JSON answer matching the schema. This
	// is independent from tool execution and compatible with reasoning.
	OutputSchema *Schema

	// ToolChoice forces execution of the named tool. Empty leaves tool use
	// up to the model. Use OutputSchema for structured answers.
	ToolChoice string
}

// SystemBlock is a system prompt segment with optional cache breakpoint metadata.
type SystemBlock struct {
	Text            string
	CacheBreakpoint bool
}

// Tool defines a tool that the model can call.
type Tool struct {
	Name        string
	Description string
	Parameters  any // Struct type for JSON Schema generation
}

// CacheRetention controls prompt caching behavior.
//
// Anthropic uses cache_control markers plus the prompt-caching-2024-07-31 beta
// header. OpenAI caching is automatic; we only parse cached token counts from
// response usage details.
type CacheRetention string

const (
	// CacheNone disables caching.
	CacheNone CacheRetention = "none"
	// CacheShort caches for ~5 minutes.
	CacheShort CacheRetention = "short"
	// CacheLong caches for ~1 hour.
	CacheLong CacheRetention = "long"
)

// ThinkingLevel controls the amount of reasoning the model performs.
type ThinkingLevel string

const (
	// ThinkingOff disables thinking where supported. On Sonnet 5.5 it
	// disables up-front thinking; progress between tool calls remains.
	ThinkingOff ThinkingLevel = "off"
	// ThinkingMinimal enables minimal thinking.
	ThinkingMinimal ThinkingLevel = "minimal"
	// ThinkingLow enables low thinking.
	ThinkingLow ThinkingLevel = "low"
	// ThinkingMedium enables medium thinking.
	ThinkingMedium ThinkingLevel = "medium"
	// ThinkingHigh enables high thinking.
	ThinkingHigh ThinkingLevel = "high"
	// ThinkingXHigh enables extra-high thinking.
	ThinkingXHigh ThinkingLevel = "xhigh"
	// ThinkingMax requests the maximum effort on models supporting it.
	ThinkingMax ThinkingLevel = "max"
)

// StreamOptions contains options for streaming completions.
//
// Output is bounded by MaxTokens when the caller has a number in mind,
// or by the model's own output ceiling when MaxOutput is set (OpenAI APIs
// use their provider default when the ceiling is unknown). The two
// are exclusive. With neither, the package sends the model's ceiling
// where it knows one (Model.MaxTokens) and otherwise leaves the choice
// to the provider — which OpenAI's APIs allow and Anthropic's does not,
// so an Anthropic call with no ceiling known is an error rather than a
// number this package made up.
type StreamOptions struct {
	Temperature    *float64
	MaxTokens      *int
	MaxOutput      bool
	CacheRetention CacheRetention
	ThinkingLevel  ThinkingLevel
	SessionID      string
	UserAgent      string
}

// Passthrough is how a conversation is read and written anywhere on its way
// through the fleet: it holds what models and tools wrote, and provider items
// kept verbatim for replay. Invalid UTF-8 or a repeated name in any of it
// mustn't fail the turn, because a history is replayed whole and would fail
// the same way on every retry.
var Passthrough = lenientjson.Text
