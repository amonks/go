package llm

import "slices"

// decisionModels are the Jev versions TypeSafe serves, newest first, by the
// versioned ids its API answers as (https://docs.typesafe.ai/models). A
// version stays until TypeSafe retires it, however long before it says when;
// a caller of ours moves off it sooner (specs/model-releases.md § Jev). The
// first is every caller's default, so a new one is declared with each caller
// proven on it. An alias (jev-latest,
// jev-preview) is not one: TypeSafe moves it without notice, and a caller's
// thresholds are read off one version's probabilities.
//
// Every version takes the questions this package asks. What only some take
// (box questions, from 1.14 on) it has no form for.
var decisionModels = []string{"jev-1.16.0", "jev-1.14.0", "jev-1.13.0"}

// DecisionModels lists the models Decide can ask, newest first: a host's
// default is the first, and a caller that names another names one of these.
func DecisionModels() []string { return slices.Clone(decisionModels) }
