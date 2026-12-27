package engine

import (
	"testing"
)

func TestModelRouterAndCost(t *testing.T) {
	router := NewModelRouter()

	model, err := router.SelectModel(TierStrong)
	if err != nil {
		t.Fatalf("unexpected error selecting strong model: %v", err)
	}

	if model.ModelName != "nvidia/nemotron-3.5-super-vl" {
		t.Errorf("expected nemotron model, got %s", model.ModelName)
	}

	cost := CalculateCost(model, 1_000_000, 1_000_000)
	expectedCost := 2.0 + 8.0
	if cost != expectedCost {
		t.Errorf("expected cost %f, got %f", expectedCost, cost)
	}
}
