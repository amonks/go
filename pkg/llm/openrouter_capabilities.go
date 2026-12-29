package llm

// openRouterModels are the models the package declares on OpenRouter's
// Anthropic-compatible Messages API, by OpenRouter's slug. OpenRouter lists
// hundreds; one is declared here because the owner asked for it, never
// because it is listed.
//
// OpenRouter serves nothing itself: it hands each call to one of a model's
// hosts, which differ in price (by forty times, for DeepSeek V4.1 Flash
// 1214), in precision, and in what they keep. The fleet prices a call by
// its model, so a model's hosts here all charge the one price
// pkg/modelprice records, and all are on OpenRouter's zero-data-retention
// list (https://openrouter.ai/api/v1/endpoints/zdr), since what a session
// sends is private. Each slug names exactly one endpoint: a slug also
// matches every endpoint beneath it, so Fireworks, whose "fireworks" would
// take in its spot and US endpoints at other prices, can't be named.
//
// Sources: https://openrouter.ai/api/v1/models (efforts, input, window) and
// https://openrouter.ai/api/v1/models/<slug>/endpoints (hosts, prices, each
// host's output ceiling).
//
//   - DeepSeek V4.1 Flash 1214, the 2026-12-14 snapshot, thinks unless told
//     not to, at low, high (its default) or max, and reads images. Its hosts
//     charge DeepSeek's list price. DeepSeek's own endpoint is left out: it
//     doubles its price at weekday peak hours and is not on the
//     zero-retention list.
var openRouterModels = map[string]compatibleModel{
	"deepseek/deepseek-v4.1-flash-1214": {
		efforts: []string{"low", "high", "max"},
		off:     true, images: true, window: 1_048_576, output: 943_718,
		hosts: []string{"coreweave/fp8", "digitalocean"},
	},
}

// A Route is what a call to OpenRouter says about who may serve it and what
// may run beside the model: the request's "provider", "service_tier" and
// "plugins" fields.
type Route struct {
	Provider    RouteProvider `json:"provider"`
	ServiceTier string        `json:"service_tier"`
	Plugins     []RoutePlugin `json:"plugins"`
}

// RouteProvider is OpenRouter's provider preferences, those the fleet sets.
type RouteProvider struct {
	Only           []string `json:"only"`
	Sort           string   `json:"sort"`
	ZDR            bool     `json:"zdr"`
	DataCollection string   `json:"data_collection"`
}

// RoutePlugin is one of OpenRouter's plugins, as the fleet sets it.
type RoutePlugin struct {
	ID  string         `json:"id"`
	PDF RoutePDFParser `json:"pdf"`
}

// RoutePDFParser names what turns a PDF into text.
type RoutePDFParser struct {
	Engine string `json:"engine"`
}

// RouteFor is the route a declared OpenRouter model's calls carry: its
// declared hosts alone, held to zero retention, at the standard tier, whose
// price is the one recorded. OpenRouter keeps a conversation on one host
// while its cache is warm and moves it to the other when that host fails.
// Sorting by price is what holds it there: unsorted, OpenRouter reorders the
// hosts of every call that carries tools by how each is performing, and can
// move a conversation off its cache to do it
// (https://openrouter.ai/docs/guides/routing/auto-exacto). The hosts charge
// alike, so the sort prefers neither by price.
//
// The route also names the free PDF parser, Cloudflare's. For a model that
// takes no files OpenRouter reads a PDF itself, and unless told otherwise
// has Mistral do it at $2 a thousand pages, on every request the PDF rides
// in: a bill no token count shows. Zero retention covers the hosts, not the
// parser (https://openrouter.ai/docs/guides/overview/multimodal/pdfs).
func RouteFor(id string) (Route, bool) {
	m, ok := openRouterModels[id]
	if !ok {
		return Route{}, false
	}
	return Route{
		Provider:    RouteProvider{Only: m.hosts, Sort: "price", ZDR: true, DataCollection: "deny"},
		ServiceTier: "default",
		Plugins:     []RoutePlugin{{ID: "file-parser", PDF: RoutePDFParser{Engine: "cloudflare-ai"}}},
	}, true
}
