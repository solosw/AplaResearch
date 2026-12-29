package link

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/solosw/AplaResearch/sdk"
)

func ParseDependencies(id string, raw json.RawMessage) ([]string, error) {
	var deps []string
	if raw != nil && (json.Unmarshal(raw, &deps) != nil || deps == nil) {
		return nil, fmt.Errorf("插件 %s 的 dependencies 必须是插件 ID 数组", id)
	}
	return deps, ValidateDependencies(id, deps)
}

func ValidateDependencies(id string, deps []string) error {
	if !sdk.ValidPluginID(id) {
		return fmt.Errorf("无效的插件 ID %q", id)
	}
	seen := make(map[string]bool, len(deps))
	for _, dep := range deps {
		key := strings.ToLower(dep)
		switch {
		case !sdk.ValidPluginID(dep):
			return fmt.Errorf("插件 %s 的依赖 ID 无效 %q", id, dep)
		case strings.EqualFold(id, dep):
			return fmt.Errorf("插件 %s 不能依赖自身", id)
		case seen[key]:
			return fmt.Errorf("插件 %s 的依赖 %s 重复", id, dep)
		}
		seen[key] = true
	}
	return nil
}

// ActivationItem records the installation shown when the user chose to enable a plugin.
type ActivationItem struct {
	ID, Version string
	Enabled     bool
}

// ActivationPlan includes the root last and each transitive dependency once.
func ActivationPlan(plugins []Plugin, id string) ([]ActivationItem, error) {
	graph := make(map[string][]string, len(plugins))
	items := make(map[string]ActivationItem, len(plugins))
	for _, p := range plugins {
		graph[p.ID] = p.Dependencies
		items[p.ID] = ActivationItem{p.ID, p.Version, p.Enabled}
	}
	order, err := DependencyOrder([]string{id}, graph)
	if err != nil {
		return nil, err
	}
	plan := make([]ActivationItem, len(order))
	for i, dep := range order {
		plan[i] = items[dep]
	}
	return plan, nil
}

// DependencyOrder visits only the requested roots and their dependencies, prerequisites first.
func DependencyOrder(roots []string, graph map[string][]string) ([]string, error) {
	var order, stack []string
	done := map[string]bool{}
	active := map[string]int{}
	var visit func(string) error
	visit = func(id string) error {
		if done[id] {
			return nil
		}
		if i, ok := active[id]; ok {
			return fmt.Errorf("插件循环依赖 %s", strings.Join(append(stack[i:], id), " → "))
		}
		deps, ok := graph[id]
		if !ok {
			return fmt.Errorf("缺少依赖插件 %s", strings.Join(append(stack, id), " → "))
		}
		if err := ValidateDependencies(id, deps); err != nil {
			return err
		}
		active[id] = len(stack)
		stack = append(stack, id)
		for _, dep := range deps {
			if err := visit(dep); err != nil {
				return err
			}
		}
		stack = stack[:len(stack)-1]
		delete(active, id)
		done[id] = true
		order = append(order, id)
		return nil
	}
	for _, id := range roots {
		if err := visit(id); err != nil {
			return nil, err
		}
	}
	return order, nil
}
