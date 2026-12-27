package engine

import (
	"errors"
)

type ModelTier string

const (
	TierDeterministic ModelTier = "deterministic"
	TierSmall         ModelTier = "small"
	TierMedium        ModelTier = "medium"
	TierStrong        ModelTier = "strong"
)

type ModelConfig struct {
	Provider     string    `json:"provider"`
	ModelName    string    `json:"model_name"`
	Tier         ModelTier `json:"tier"`
	CostPerInput float64   `json:"cost_per_input"`  // per 1M tokens
	CostPerOutput float64  `json:"cost_per_output"` // per 1M tokens
}

type ModelRouter struct {
	models map[ModelTier][]ModelConfig
}

func NewModelRouter() *ModelRouter {
	r := &ModelRouter{
		models: make(map[ModelTier][]ModelConfig),
	}
	// Register default models
	r.Register(ModelConfig{
		Provider:      "openrouter",
		ModelName:     "nvidia/nemotron-3.5-super-vl",
		Tier:          TierStrong,
		CostPerInput:  2.0,
		CostPerOutput: 8.0,
	})
	r.Register(ModelConfig{
		Provider:      "openrouter",
		ModelName:     "openai/gpt-4o-mini",
		Tier:          TierSmall,
		CostPerInput:  0.15,
		CostPerOutput: 0.60,
	})
	return r
}

func (r *ModelRouter) Register(config ModelConfig) {
	r.models[config.Tier] = append(r.models[config.Tier], config)
}

func (r *ModelRouter) SelectModel(tier ModelTier) (ModelConfig, error) {
	candidates, ok := r.models[tier]
	if !ok || len(candidates) == 0 {
		// Fallback to strong or any available
		for _, models := range r.models {
			if len(models) > 0 {
				return models[0], nil
			}
		}
		return ModelConfig{}, errors.New("no models registered in router")
	}
	return candidates[0], nil
}

func CalculateCost(cfg ModelConfig, inputTokens, outputTokens int) float64 {
	inputCost := (float64(inputTokens) / 1_000_000.0) * cfg.CostPerInput
	outputCost := (float64(outputTokens) / 1_000_000.0) * cfg.CostPerOutput
	return inputCost + outputCost
}
