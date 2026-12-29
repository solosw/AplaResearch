package store

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"aplaresearch/internal/link"
)

// The caller holds the registry lock. Start with the proposed package, not
// the currently installed version, so updates cannot introduce a cycle.
func resolveDependencies(base string, p Plugin, mode packageMode, enabled map[string]bool) ([]string, error) {
	return resolveVersions(base, p, mode, enabled, nil)
}

func resolveVersions(base string, p Plugin, mode packageMode, enabled map[string]bool, versions map[string]string) ([]string, error) {
	if versions != nil {
		versions[p.ID] = p.Version
	}
	if len(p.Dependencies) == 0 {
		return []string{p.ID}, nil
	}
	graph := map[string][]string{p.ID: p.Dependencies}
	pending := slices.Clone(p.Dependencies)
	for len(pending) != 0 {
		id := pending[0]
		pending = pending[1:]
		if _, seen := graph[id]; seen {
			continue
		}
		dep, err := validatePackage(filepath.Join(base, id), id, mode)
		if err != nil {
			return nil, fmt.Errorf("插件 %s 的依赖 %s 未安装或无效: %w", p.ID, id, err)
		}
		if versions != nil {
			versions[id] = dep.Version
		}
		graph[id] = dep.Dependencies
		pending = append(pending, dep.Dependencies...)
	}
	return dependencyOrder(p.ID, graph, enabled)
}

// A nil enabled map checks installation only. Explicit enablement applies
// the entire returned order with a single write to the registry.
func dependencyOrder(id string, graph map[string][]string, enabled map[string]bool) ([]string, error) {
	order, err := link.DependencyOrder([]string{id}, graph)
	if err != nil {
		return nil, err
	}
	if enabled != nil {
		for _, dep := range order {
			if dep != id && !enabled[dep] {
				return nil, fmt.Errorf("请先启用插件 %s 的依赖 %s", id, dep)
			}
		}
	}
	return order, nil
}

// Disabling checks active consumers only. Uninstalling checks all packages,
// including disabled ones. An unrelated broken installation must not block repairs.
func checkDependents(base, id string, enabled map[string]bool) error {
	entries, err := os.ReadDir(base)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !externalID(name) || name == id || enabled != nil && !enabled[name] {
			continue
		}
		p, err := validatePackage(filepath.Join(base, name), name, launchPlugin)
		if err == nil && slices.Contains(p.Dependencies, id) {
			if enabled != nil {
				return fmt.Errorf("插件 %s 依赖 %s，请先停用 %s", name, id, name)
			}
			return fmt.Errorf("插件 %s 依赖 %s，请先卸载 %s", name, id, name)
		}
	}
	return nil
}
