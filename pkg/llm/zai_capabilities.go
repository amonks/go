package llm

// zaiLowHighMax are the efforts of the models that always think: "only
// max, high and low are supported. Any other input will result in an
// error" on the API, which the Anthropic endpoint enforces too
// (output_config.effort "medium" is a 400 naming "low, high, or max").
var zaiLowHighMax = []string{"low", "high", "max"}

// zaiModels are the models the package declares on Z.ai's Messages API:
// each model Z.ai's /api/paas/v4/models lists that has a model page and
// a published price, every one a chat model with tool calling, which is
// what Claude Code — the harness the fleet runs GLM under — drives.
// Sources: each model's page under https://docs.z.ai/guides/llm/<id>
// (GLM-5.3-Flash's, https://docs.z.ai/guides/vlm/glm-5.3-flash, serves
// its FlashX and FlashX-Legal too), the thinking pages
// https://docs.z.ai/guides/capabilities/thinking and
// .../thinking-mode, and https://docs.z.ai/guides/overview/pricing.
//
//   - GLM-5.4, 5.3 and the 5.3 Flash models always think, at low, high
//     or max; 5.4 and the Flash models read images ("Video / Image /
//     Text / File"), 5.3 text alone; each has a 1M window. FlashX is
//     Flash served faster; FlashX-Legal is a legal-domain fine-tune of
//     Flash ("GLM-Legal"), its page Flash's, so it is declared with
//     Flash's facts (the pricing page files it under text models, which
//     makes no claim about its input the page doesn't).
//   - GLM-5.2 can stop thinking, and takes max (its default), xhigh,
//     high, medium, low and minimal; "none or minimal indicate that the
//     model stops thinking; low/medium are mapped to high; xhigh is
//     mapped to max". Text alone, 1M.
//   - GLM-5.1, 5, 4.7, 4.6, 4.5 and 4.5-Air take no effort
//     ("reasoning_effort ... only supported by GLM-5.2 and above") and
//     may be told not to think; 5.1, 5 and 4.7 think by default, and 4.6
//     and the 4.5 models as they decide ("different from the default
//     hybrid thinking in GLM-4.6", .../thinking-mode). Text alone; 200K
//     windows, 4.5's 128K. The thinking page's "forced thinking" for
//     4.7 is what thinking "enabled" does there, rather than deciding;
//     "disabled" still stops it, as 4.7's page says, answering with no
//     thinking and no reasoning tokens on both endpoints (probed
//     2026-12-21).
//   - Each page's "Maximum Output Tokens" is 128K, but the 4.5 page's,
//     which is 96K; the K is read as a thousand, a ceiling under either
//     reading.
//
// glm-5-turbo has a page but no price, so it stays out (llmproxy's
// leftOut). A model leaves the table once Z.ai says it is leaving; its
// list carries no lifecycle, so the source is its docs.
var zaiModels = map[string]compatibleModel{
	"glm-5.4":              {efforts: zaiLowHighMax, images: true, window: 1_000_000, output: 128_000},
	"glm-5.3":              {efforts: zaiLowHighMax, window: 1_000_000, output: 128_000},
	"glm-5.3-flash":        {efforts: zaiLowHighMax, images: true, window: 1_000_000, output: 128_000},
	"glm-5.3-flashx":       {efforts: zaiLowHighMax, images: true, window: 1_000_000, output: 128_000},
	"glm-5.3-flashx-legal": {efforts: zaiLowHighMax, images: true, window: 1_000_000, output: 128_000},
	"glm-5.2": {
		efforts:  []string{"minimal", "low", "medium", "high", "xhigh", "max"},
		servedAs: map[ThinkingLevel]ThinkingLevel{ThinkingMinimal: ThinkingOff, ThinkingLow: ThinkingHigh, ThinkingMedium: ThinkingHigh, ThinkingXHigh: ThinkingMax},
		off:      true, window: 1_000_000, output: 128_000,
	},
	"glm-5.1":     {off: true, window: 200_000, output: 128_000},
	"glm-5":       {off: true, window: 200_000, output: 128_000},
	"glm-4.7":     {off: true, window: 200_000, output: 128_000},
	"glm-4.6":     {off: true, window: 200_000, output: 128_000},
	"glm-4.5":     {off: true, window: 128_000, output: 96_000},
	"glm-4.5-air": {off: true, window: 128_000, output: 96_000},
}
