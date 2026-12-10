package llm

// bedrockModel is one model declared on Bedrock's Responses API: the
// reasoning efforts its model card documents, whether it reads images,
// and its context window in tokens.
type bedrockModel struct {
	efforts []string
	images  bool
	window  int
}

// bedrockModels are the models the package declares on Bedrock's
// Responses API, by the inference profile a call names — Bedrock serves
// Ergo through cross-Region profiles alone. Sources: each model's card in
// the Bedrock user guide, for Ergo
// https://docs.aws.amazon.com/bedrock/latest/userguide/model-card-amazon-ergo-1-0.html,
// whose sample takes reasoning_effort "low | medium | high | xhigh | max
// ("none" returns 400)", whose input modality is text alone, and whose
// context window is 1M tokens (Bedrock's control plane publishes no
// limits, so the card's prose is the source: ModelLimits). The
// global profile is declared and the US one (us.amazon.ergo-1.0) is not:
// the same model at a tenth more, its routing held to US Regions, which
// nothing here needs. A model leaves the table once Bedrock marks it
// legacy or dates its end of life (its ListFoundationModels lifecycle).
var bedrockModels = map[string]bedrockModel{
	"global.amazon.ergo-1.0": {efforts: []string{"low", "medium", "high", "xhigh", "max"}, window: 1_000_000},
}

// BedrockContextWindow is the context window, in tokens, of a model the
// package declares on Bedrock, as its model card states it; false for
// one it doesn't declare. llmproxy's Bedrock pass-through bounds a
// request's size by it.
func BedrockContextWindow(id string) (int, bool) {
	m, ok := bedrockModels[id]
	return m.window, ok
}

// bedrockModelKnown reports whether the package declares id on Bedrock.
func bedrockModelKnown(id string) bool {
	_, ok := bedrockModels[id]
	return ok
}

// ReadsTextAlone reports whether the package knows the model takes no
// image input — a declared Bedrock model whose card names text as its
// only input modality — and so refuses a request carrying one before
// sending it. Like SupportsToolChoice it states a known restriction: an
// unknown model gets no such claim, and the provider decides.
func (m Model) ReadsTextAlone() bool {
	if m.API != APIBedrockResponses {
		return false
	}
	model, ok := bedrockModels[m.ID]
	return ok && !model.images
}

// requestHasImages reports whether any message of the request carries an
// image, a user's or a tool result's.
func requestHasImages(req Request) bool {
	for _, msg := range req.Messages {
		var blocks []ContentBlock
		switch m := msg.(type) {
		case UserMessage:
			blocks = m.Content
		case ToolResultMessage:
			blocks = m.Content
		}
		if len(imageBlocks(blocks)) > 0 {
			return true
		}
	}
	return false
}
