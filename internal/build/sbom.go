package build

import (
	"fmt"
	"io"
	"net/url"
	"runtime/debug"
	"slices"
	"strings"
)

type bomComponent struct {
	Type       string         `json:"type"`
	Ref        string         `json:"bom-ref"`
	Name       string         `json:"name"`
	Version    string         `json:"version,omitempty"`
	PURL       string         `json:"purl,omitempty"`
	Hashes     []bomHash      `json:"hashes,omitempty"`
	Licenses   []bomLicense   `json:"licenses,omitempty"`
	References []bomReference `json:"externalReferences,omitempty"`
}

type bomHash struct {
	Algorithm string `json:"alg"`
	Content   string `json:"content"`
}

type bomLicense struct {
	Expression string `json:"expression"`
}

type bomReference struct {
	Type   string    `json:"type"`
	URL    string    `json:"url"`
	Hashes []bomHash `json:"hashes,omitempty"`
}

type bomMetadata struct {
	Component bomComponent `json:"component"`
}

type cyclonedxBOM struct {
	Schema     string         `json:"$schema"`
	Format     string         `json:"bomFormat"`
	Spec       string         `json:"specVersion"`
	Version    int            `json:"version"`
	Metadata   bomMetadata    `json:"metadata"`
	Components []bomComponent `json:"components"`
}

func writeSBOM(w io.Writer, plan Plan, manifest Manifest, info *debug.BuildInfo) error {
	nodes, phpID, err := nativeNodes(plan, manifest.AppDigest)
	if err != nil {
		return err
	}
	bom := cyclonedxBOM{
		Schema: "https://cyclonedx.org/schema/bom-1.6.schema.json",
		Format: "CycloneDX", Spec: "1.6", Version: 1,
		Metadata: bomMetadata{Component: bomComponent{
			Type: "application", Ref: "frankenphp", Name: "FrankenPHP",
			Version:    manifest.FrankenPHP,
			Hashes:     []bomHash{{Algorithm: "SHA-256", Content: manifest.SHA256}},
			Licenses:   []bomLicense{{Expression: "MIT"}},
			References: []bomReference{{Type: "vcs", URL: "https://github.com/php/frankenphp/tree/" + manifest.FrankenPHP}},
		}},
	}

	extensionSources := make(map[string]bool)
	for _, node := range nodes[:len(nodes)-1] {
		recipe := node.Recipe
		name := strings.TrimSuffix(recipe.ID, "-source")
		if name != recipe.ID {
			extensionSources[name] = true
		}
		if recipe.ID == phpID {
			name = "php"
		}
		bom.Components = append(bom.Components, bomComponent{
			Type: "library", Ref: "native:" + recipe.ID, Name: name, Version: recipe.Version,
			Licenses: []bomLicense{{Expression: recipe.License}},
			References: []bomReference{{
				Type: "source-distribution", URL: recipe.Source,
				Hashes: []bomHash{{Algorithm: "SHA-256", Content: recipe.SourceSHA256}},
			}},
		})
	}
	for name, version := range manifest.Runtime.Extensions {
		if extensionSources[name] {
			continue
		}
		component := bomComponent{Type: "library", Ref: "php-extension:" + name, Name: name}
		if version != nil {
			component.Version = *version
		}
		bom.Components = append(bom.Components, component)
	}
	if version, ok := strings.CutPrefix(info.GoVersion, "go"); ok {
		purl := "pkg:golang/stdlib@" + escapePURL(version)
		bom.Components = append(bom.Components, bomComponent{
			Type: "library", Ref: purl, Name: "stdlib", Version: version, PURL: purl,
		})
	}

	// BuildInfo enumerates modules in this executable, including effective replacements.
	seen := make(map[string]bool)
	for _, dependency := range info.Deps {
		module := dependency
		if dependency.Replace != nil {
			module = dependency.Replace
		}
		purl := "pkg:golang/" + escapeModulePath(module.Path) + "@" + escapePURL(module.Version)
		component := bomComponent{Type: "library", Ref: purl, Name: module.Path, Version: module.Version, PURL: purl}
		if module.Version == "" || module.Version == "(devel)" {
			component = bomComponent{Type: "library", Ref: "go-local:" + dependency.Path, Name: dependency.Path}
			if dependency.Path == "github.com/dunglas/frankenphp" || dependency.Path == "github.com/php/frankenphp" {
				component.Version = manifest.FrankenPHP
			}
		}
		if !seen[component.Ref] {
			seen[component.Ref] = true
			bom.Components = append(bom.Components, component)
		}
	}
	slices.SortFunc(bom.Components, func(a, b bomComponent) int { return strings.Compare(a.Ref, b.Ref) })
	if err := WriteJSON(w, bom); err != nil {
		return fmt.Errorf("encode CycloneDX SBOM: %w", err)
	}
	return nil
}

func escapeModulePath(path string) string {
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		segments[i] = escapePURL(segment)
	}
	return strings.Join(segments, "/")
}

func escapePURL(value string) string {
	return strings.ReplaceAll(url.PathEscape(value), "+", "%2B")
}
