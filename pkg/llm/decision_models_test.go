package llm

import (
	"fmt"
	"slices"
	"testing"
)

// The first version is every caller's default, so the order is the
// versions' own, newest first, and none is an alias.
func TestDecisionModelsNewestFirst(t *testing.T) {
	var versions [][]int
	for _, id := range DecisionModels() {
		v := make([]int, 3)
		if n, err := fmt.Sscanf(id, "jev-%d.%d.%d", &v[0], &v[1], &v[2]); n != 3 || err != nil || id != fmt.Sprintf("jev-%d.%d.%d", v[0], v[1], v[2]) {
			t.Errorf("%s is not a versioned id", id)
		}
		versions = append(versions, v)
	}
	if len(versions) == 0 {
		t.Fatal("no decision models are declared")
	}
	for i := 1; i < len(versions); i++ {
		if slices.Compare(versions[i-1], versions[i]) <= 0 {
			t.Errorf("%v is listed before %v", versions[i-1], versions[i])
		}
	}
}
