// Package native executes independently versioned recipes and caches their outputs.
package native

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type InputFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type Recipe struct {
	Files          []InputFile `json:"files,omitempty"`
	ID             string      `json:"id"`
	Version        string      `json:"version"`
	Source         string      `json:"source"`
	SourceExcludes []string    `json:"source_excludes,omitempty"`
	SourceSHA256   string      `json:"source_sha256"`
	License        string      `json:"license"`
	Dependencies   []string    `json:"dependencies,omitempty"`
	Outputs        []string    `json:"outputs"`
	Commands       [][]string  `json:"commands"`
	InstallPath    string      `json:"install_path,omitempty"`
	Revision       int         `json:"revision"`
}

type Node struct {
	Environment Environment
	Recipe      Recipe
	Key         string
}

type Environment struct {
	Target    string
	Toolchain string
}

func Plan(recipes []Recipe, env Environment) ([]Node, error) {
	registry := make(map[string]Recipe, len(recipes))
	for _, recipe := range recipes {
		if !fs.ValidPath(recipe.ID) || recipe.ID == "." || strings.Contains(recipe.ID, "/") || recipe.Version == "" || len(recipe.Outputs) == 0 {
			return nil, errors.New("recipe requires an ID, version and declared outputs")
		}
		if old, ok := registry[recipe.ID]; ok {
			return nil, fmt.Errorf("multiple definitions for %s (%s and %s)", recipe.ID, old.Version, recipe.Version)
		}
		recipe.Dependencies = slices.Clone(recipe.Dependencies)
		slices.Sort(recipe.Dependencies)
		recipe.Dependencies = slices.Compact(recipe.Dependencies)
		registry[recipe.ID] = recipe
	}
	var nodes []Node
	keys := make(map[string]string)
	active := make(map[string]bool)
	var visit func(string) error
	visit = func(id string) error {
		if active[id] {
			return fmt.Errorf("dependency cycle at %s", id)
		}
		if keys[id] != "" {
			return nil
		}
		recipe, ok := registry[id]
		if !ok {
			return fmt.Errorf("unknown dependency %s", id)
		}
		active[id] = true
		var deps []string
		for _, dep := range recipe.Dependencies {
			if err := visit(dep); err != nil {
				return fmt.Errorf("%s: %w", id, err)
			}
			deps = append(deps, keys[dep])
		}
		delete(active, id)
		key := digest(struct {
			Schema int
			Env    Environment
			Recipe Recipe
			Deps   []string
		}{1, env, recipe, deps})
		nodes = append(nodes, Node{Environment: env, Recipe: recipe, Key: key})
		keys[id] = key
		return nil
	}
	var ids []string
	for id := range registry {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		if err := visit(id); err != nil {
			return nil, err
		}
	}
	return nodes, nil
}

func digest(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type Builder func(ctx context.Context, node Node, deps map[string]string, output string) error

// Execute only schedules nodes whose dependencies have completed successfully.
func Execute(ctx context.Context, nodes []Node, workers int, cache *Cache, workspace string, log io.Writer, build Builder) error {
	if workers < 1 {
		return errors.New("worker count must be positive")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type completion struct {
		id      string
		state   string
		elapsed time.Duration
		err     error
	}
	results := make(chan completion, workers)
	available := make(map[string]string, len(nodes))
	started := make(map[string]bool, len(nodes))
	var failure error
	running := 0
	for len(available) < len(nodes) {
		if failure == nil {
			failure = ctx.Err()
		}
		for _, node := range nodes {
			if running == workers || failure != nil {
				break
			}
			if started[node.Recipe.ID] {
				continue
			}
			deps := make(map[string]string)
			for _, dep := range node.Recipe.Dependencies {
				if path, ok := available[dep]; ok {
					deps[dep] = path
				}
			}
			if len(deps) != len(node.Recipe.Dependencies) {
				continue
			}
			started[node.Recipe.ID] = true
			running++
			go func() {
				start := time.Now()
				path := filepath.Join(workspace, node.Key)
				state, err := cache.build(ctx, node, path, func(output string) error {
					return build(ctx, node, deps, output)
				})
				results <- completion{node.Recipe.ID, state, time.Since(start), err}
			}()
		}
		if running == 0 {
			if failure != nil {
				return failure
			}
			return errors.New("no schedulable nodes")
		}
		result := <-results
		running--
		fmt.Fprintf(log, "[%s] %s (%s)\n", result.id, result.state, result.elapsed.Round(time.Millisecond))
		if result.err != nil {
			if failure == nil {
				failure = fmt.Errorf("%s: %w", result.id, result.err)
				cancel()
			}
			continue
		}
		for _, node := range nodes {
			if node.Recipe.ID == result.id {
				available[result.id] = filepath.Join(workspace, node.Key)
				break
			}
		}
	}
	if failure != nil {
		return failure
	}
	return ctx.Err()
}
