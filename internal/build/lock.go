package build

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"

	"modernphp/internal/native"
)

const lockName = "modernphp.lock"

type lockedRecipe struct {
	Key    string        `json:"key"`
	Recipe native.Recipe `json:"recipe"`
}

type buildLock struct {
	Schema     int            `json:"schema"`
	Backend    string         `json:"backend"`
	Target     Target         `json:"target"`
	PHP        string         `json:"php"`
	ZTS        bool           `json:"zts"`
	Extensions []string       `json:"extensions"`
	Embed      bool           `json:"embed"`
	Builder    string         `json:"builder_image"`
	Runtime    string         `json:"runtime_image"`
	Recipes    []lockedRecipe `json:"recipes"`
}

func resolveLock(plan Plan) (buildLock, error) {
	if plan.Target.OS == "darwin" {
		return buildLock{}, errors.New("locking and offline builds are unavailable for the macOS host PHP target")
	}
	if plan.Backend != "native" {
		return buildLock{}, errors.New("lockfiles require the native backend")
	}
	nodes, _, err := nativeNodes(plan, "")
	if err != nil {
		return buildLock{}, err
	}
	lock := buildLock{
		Schema: 1, Backend: plan.Backend, Target: plan.Target, PHP: plan.PHP, ZTS: plan.ZTS,
		Extensions: plan.Extensions, Embed: plan.Embed, Builder: plan.Builder, Runtime: plan.Runtime,
	}
	for _, node := range nodes {
		lock.Recipes = append(lock.Recipes, lockedRecipe{Key: node.Key, Recipe: node.Recipe})
	}
	return lock, nil
}

func WriteLock(config string, plan Plan) (string, error) {
	lock, err := resolveLock(plan)
	if err != nil {
		return "", err
	}
	path := filepath.Join(filepath.Dir(config), lockName)
	file, err := os.CreateTemp(filepath.Dir(path), ".modernphp-lock-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	writeErr := WriteJSON(file, lock)
	closeErr := file.Close()
	if writeErr != nil {
		return "", writeErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err := os.Chmod(file.Name(), 0644); err != nil {
		return "", err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}

func CheckLock(config string, plan Plan) error {
	expected, err := resolveLock(plan)
	if err != nil {
		return err
	}
	path := filepath.Join(filepath.Dir(config), lockName)
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("read %s (run modernphp lock): %w", path, err)
	}
	defer file.Close()
	var actual buildLock
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&actual); err != nil {
		return fmt.Errorf("invalid lockfile %s: %w", path, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("invalid lockfile %s: expected one JSON object", path)
	}
	if field := lockDrift(actual, expected); field != "" {
		return fmt.Errorf("lockfile drift in %s (run modernphp lock to update %s)", field, path)
	}
	return nil
}

func lockDrift(actual, expected buildLock) string {
	for _, field := range []struct {
		name string
		have any
		want any
	}{
		{"schema", actual.Schema, expected.Schema},
		{"backend", actual.Backend, expected.Backend},
		{"target", actual.Target, expected.Target},
		{"PHP", actual.PHP, expected.PHP},
		{"ZTS", actual.ZTS, expected.ZTS},
		{"extensions", actual.Extensions, expected.Extensions},
		{"embed", actual.Embed, expected.Embed},
		{"builder image", actual.Builder, expected.Builder},
		{"runtime image", actual.Runtime, expected.Runtime},
	} {
		if !reflect.DeepEqual(field.have, field.want) {
			return field.name
		}
	}
	if len(actual.Recipes) != len(expected.Recipes) {
		return "recipe graph"
	}
	for i, recipe := range expected.Recipes {
		if !reflect.DeepEqual(actual.Recipes[i], recipe) {
			return "recipe " + recipe.Recipe.ID
		}
	}
	return ""
}
