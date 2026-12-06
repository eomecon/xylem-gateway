package main

import (
	"errors"
	"math"
	"sort"
	"strings"
	"sync/atomic"
)

type RouteDecision struct {
	Provider  string
	Model     string
	Display   string
	Quality   float64
	Cost      float64
	LatencyMs int
}

// parseModelRef 解析模型引用：
//   - "auto" 或空       → 智能选型（不限定）
//   - "provider:model"  → 限定厂商+模型（仅走该厂商，不跨厂商 fallback）
//   - "model"           → 限定模型名（跨厂商按优先级匹配）
func (r *ModelRegistry) parseModelRef(req *ChatRequest) (provider, model string) {
	m := req.Model
	if m == "" || m == "auto" {
		return "", ""
	}
	if i := strings.Index(m, ":"); i > 0 {
		pre := m[:i]
		if _, ok := r.Providers[pre]; ok {
			return pre, m[i+1:]
		}
	}
	return "", m
}

func (r *ModelRegistry) Select(req *ChatRequest, ctxLen int) ([]RouteDecision, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	providerFilter, modelFilter := r.parseModelRef(req)

	order := r.Routing.PreferenceOrder
	if providerFilter != "" {
		// 显式指定厂商：只在该厂商内选择，不参与跨厂商 fallback
		order = []string{providerFilter}
	} else {
		if len(order) == 0 {
			names := make([]string, 0, len(r.Providers))
			for name := range r.Providers {
				names = append(names, name)
			}
			sort.Strings(names)
			order = names
		}
		// 多厂商轮询: 旋转 preference_order 的起点实现负载均衡
		if r.Routing.Strategy == "round_robin" && len(order) > 1 && r.rrRouting != nil {
			start := (atomic.AddUint64(r.rrRouting, 1) - 1) % uint64(len(order))
			rot := make([]string, 0, len(order))
			rot = append(rot, order[start:]...)
			rot = append(rot, order[:start]...)
			order = rot
		}
	}

	candidates := r.collectCandidates(req, ctxLen, order, modelFilter)
	if len(candidates) == 0 && providerFilter == "" {
		// preference_order 为空、或配置的厂商已全部不存在时，按名称排序兜底，
		// 避免厂商被替换后路由整体不可用。
		candidates = r.collectCandidates(req, ctxLen, nil, modelFilter)
	}
	if len(candidates) == 0 && providerFilter == "" && modelFilter != "" {
		// 别名降级：agent 侧常常发送网关不认识的模型名（例如 Claude Code 里
		// ANTHROPIC_MODEL=xylem-v1 这类自定义 ID），此时按智能选型处理，
		// 而不是直接 400。显式写 provider:model 时仍然严格。
		candidates = r.collectCandidates(req, ctxLen, order, "")
		if len(candidates) == 0 {
			candidates = r.collectCandidates(req, ctxLen, nil, "")
		}
	}
	if len(candidates) == 0 {
		if req.Model != "" && req.Model != "auto" {
			return nil, &BadRequestError{"requested model is not available: " + req.Model}
		}
		return nil, errors.New("no available models configured")
	}
	return candidates, nil
}

// collectCandidates 按 order 收集路由候选；order 为空时按厂商名称排序。
// modelFilter 非空时只保留该模型名。调用方需持有读锁。
func (r *ModelRegistry) collectCandidates(req *ChatRequest, ctxLen int, order []string, modelFilter string) []RouteDecision {
	if len(order) == 0 {
		names := make([]string, 0, len(r.Providers))
		for name := range r.Providers {
			names = append(names, name)
		}
		sort.Strings(names)
		order = names
	}
	preference := r.Routing.Preference
	if preference == "" {
		preference = prefQuality
	}
	candidates := []RouteDecision{}
	for _, name := range order {
		p, ok := r.Providers[name]
		if !ok || !isEnabled(p.Enabled) {
			continue
		}
		for _, m := range rankModels(p, ctxLen, preference) {
			if modelFilter != "" && m.Name != modelFilter {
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
	return candidates
}

// rankModels 按智能选型偏好排序可用模型（过滤停用模型与超出上下文窗口的模型）。
func rankModels(p *ProviderConfig, ctxLen int, preference string) []ModelConfig {
	var models []ModelConfig
	for _, m := range p.Models {
		if !isEnabled(m.Enabled) {
			continue
		}
		if m.MaxContext > 0 && m.MaxContext < ctxLen {
			continue
		}
		models = append(models, m)
	}
	if len(models) < 2 {
		return models
	}
	switch preference {
	case prefCost:
		sort.SliceStable(models, func(i, j int) bool {
			if models[i].Cost != models[j].Cost {
				return models[i].Cost < models[j].Cost
			}
			return models[i].Quality > models[j].Quality
		})
	case prefBalanced:
		// 归一化加权: 质量 0.5 + 成本 0.3 + 延迟 0.2
		minQ, maxQ := models[0].Quality, models[0].Quality
		minC, maxC := models[0].Cost, models[0].Cost
		minL, maxL := float64(models[0].LatencyMs), float64(models[0].LatencyMs)
		for _, m := range models {
			minQ = math.Min(minQ, m.Quality)
			maxQ = math.Max(maxQ, m.Quality)
			minC = math.Min(minC, m.Cost)
			maxC = math.Max(maxC, m.Cost)
			minL = math.Min(minL, float64(m.LatencyMs))
			maxL = math.Max(maxL, float64(m.LatencyMs))
		}
		norm := func(v, lo, hi float64) float64 {
			if hi == lo {
				return 1
			}
			return (v - lo) / (hi - lo)
		}
		score := func(m ModelConfig) float64 {
			return 0.5*norm(m.Quality, minQ, maxQ) +
				0.3*(1-norm(m.Cost, minC, maxC)) +
				0.2*(1-norm(float64(m.LatencyMs), minL, maxL))
		}
		sort.SliceStable(models, func(i, j int) bool { return score(models[i]) > score(models[j]) })
	default: // quality
		sort.SliceStable(models, func(i, j int) bool {
			if models[i].Quality != models[j].Quality {
				return models[i].Quality > models[j].Quality
			}
			if models[i].Cost != models[j].Cost {
				return models[i].Cost < models[j].Cost
			}
			return models[i].LatencyMs < models[j].LatencyMs
		})
	}
	return models
}

func estimateContextLength(req *ChatRequest) int {
	total := 0
	for _, m := range req.Messages {
		total += len(m.Role) + len(m.Content)
	}
	return total
}
