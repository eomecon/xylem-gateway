package main

import (
	"errors"
	"sort"
)

type RouteDecision struct {
	Provider  string
	Model     string
	Display   string
	Quality   float64
	Cost      float64
	LatencyMs int
}

func (r *ModelRegistry) Select(req *ChatRequest, ctxLen int) ([]RouteDecision, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	order := r.Routing.PreferenceOrder
	if len(order) == 0 {
		names := make([]string, 0, len(r.Providers))
		for name := range r.Providers {
			names = append(names, name)
		}
		sort.Strings(names)
		order = names
	}
	candidates := []RouteDecision{}
	for _, name := range order {
		p, ok := r.Providers[name]
		if !ok {
			continue
		}
		for _, m := range rankModels(p, ctxLen) {
			if req.Model != "" && m.Name != req.Model {
				continue
			}
			candidates = append(candidates, RouteDecision{
				Provider:  p.Name,
				Model:     m.Name,
				Display:   m.Display,
				Quality:   m.Quality,
				Cost:      m.Cost,
				LatencyMs: m.LatencyMs,
			})
		}
	}
	if len(candidates) == 0 {
		return nil, errors.New("no available models configured")
	}
	return candidates, nil
}

func rankModels(p *ProviderConfig, ctxLen int) []ModelConfig {
	var models []ModelConfig
	for _, m := range p.Models {
		if m.MaxContext > 0 && m.MaxContext < ctxLen {
			continue
		}
		models = append(models, m)
	}
	sort.SliceStable(models, func(i, j int) bool {
		if models[i].Quality != models[j].Quality {
			return models[i].Quality > models[j].Quality
		}
		if models[i].Cost != models[j].Cost {
			return models[i].Cost < models[j].Cost
		}
		return models[i].LatencyMs < models[j].LatencyMs
	})
	return models
}

func estimateContextLength(req *ChatRequest) int {
	total := 0
	for _, m := range req.Messages {
		total += len(m.Role) + len(m.Content)
	}
	return total
}
