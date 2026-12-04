package build

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"modernphp/internal/native"
)

const (
	builderImage    = "docker.io/dunglas/frankenphp@sha256:38a1294ebf2f759573810eb0b347f680041a8bf69ff7bf2a504a1368083d5790"
	runtimeImage    = "docker.io/library/debian@sha256:c67e92c8099ba22853ab4cfda7cfb494d253d6012ca82dee98ba8976772af018"
	pinnedPHP       = native.DefaultPHPVersion
	frankenRevision = "30c6bb778ebbb56d7dceb939993160210fba01b2"
)

type Target struct {
	Type string `yaml:"type" json:"type"`
	OS   string `yaml:"os" json:"os"`
	Arch string `yaml:"arch" json:"arch"`
	Libc string `yaml:"libc" json:"libc"`
}

type config struct {
	Schema int
	PHP    struct {
		Version string
		ZTS     bool
	}
	Target      Target
	Extensions  []string
	Application struct {
		Path    string
		Embed   bool
		Exclude []string
	}
	Build struct {
		Backend string
		Cache   bool
	}
	Output struct {
		Path string
	}
}

type NativeStep struct {
	ID           string   `json:"id"`
	Dependencies []string `json:"dependencies,omitempty"`
}

type Plan struct {
	Cache      bool         `json:"cache"`
	Steps      []NativeStep `json:"steps,omitempty"`
	Schema     int          `json:"schema"`
	Backend    string       `json:"backend"`
	Target     Target       `json:"target"`
	PHP        string       `json:"php"`
	ZTS        bool         `json:"zts"`
	Extensions []string     `json:"extensions"`
	App        string       `json:"application"`
	Embed      bool         `json:"embed"`
	Exclude    []string     `json:"exclude,omitempty"`
	Output     string       `json:"output"`
	Builder    string       `json:"builder_image"`
	Runtime    string       `json:"runtime_image"`
}

func Load(path string) (Plan, error) { return LoadBackend(path, "") }

func LoadBackend(path, backend string) (Plan, error) {
	file, err := os.Open(path)
	if err != nil {
		return Plan{}, err
	}
	defer file.Close()
	linux := Target{"frankenphp", "linux", "amd64", "glibc"}
	darwin := Target{"frankenphp", "darwin", "arm64", "libsystem"}
	cfg := config{Schema: 1, Target: Target{Type: linux.Type, OS: linux.OS, Arch: linux.Arch}}
	cfg.PHP.Version, cfg.PHP.ZTS = "8.5", true
	cfg.Build.Backend = "native"
	cfg.Build.Cache = true
	cfg.Application.Embed = true
	cfg.Output.Path = "dist/app"

	decoder := yaml.NewDecoder(file)
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return Plan{}, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return Plan{}, errors.New("configuration must contain exactly one YAML document")
	}
	if backend != "" {
		cfg.Build.Backend = backend
	}
	if cfg.Target.Libc == "" {
		cfg.Target.Libc = linux.Libc
		if cfg.Target.OS == darwin.OS {
			cfg.Target.Libc = darwin.Libc
		}
	}
	if cfg.Schema != 1 || (cfg.Target != linux && cfg.Target != darwin) || !cfg.PHP.ZTS {
		return Plan{}, errors.New("requires schema 1, FrankenPHP linux/amd64/glibc or darwin/arm64/libsystem, and PHP ZTS")
	}
	if cfg.Target == darwin && cfg.Build.Backend != "native" {
		return Plan{}, errors.New("darwin/arm64 requires the native backend")
	}
	release, err := native.ResolvePHPVersion(cfg.PHP.Version)
	if err != nil {
		return Plan{}, err
	}
	switch cfg.Build.Backend {
	case "upstream":
		if release.Version != pinnedPHP {
			return Plan{}, fmt.Errorf("upstream reference requires PHP %s; use the native backend for PHP %s", pinnedPHP, release.Version)
		}
		if cfg.Extensions == nil {
			cfg.Extensions = slices.Clone(bootstrapExtensions)
		}
	case "native":
		if cfg.Extensions == nil {
			cfg.Extensions = release.DefaultExtensions()
			if cfg.Target == darwin {
				cfg.Extensions = slices.Clone(bootstrapExtensions)
			}
		}
	default:
		return Plan{}, fmt.Errorf("unsupported backend %q", cfg.Build.Backend)
	}
	slices.Sort(cfg.Extensions)
	for i, name := range cfg.Extensions {
		if i > 0 && name == cfg.Extensions[i-1] {
			return Plan{}, fmt.Errorf("duplicate extension %q", name)
		}
	}
	if cfg.Build.Backend == "upstream" {
		if len(cfg.Extensions) == 0 {
			return Plan{}, errors.New("at least one upstream extension is required")
		}
		for _, name := range cfg.Extensions {
			if !slices.Contains(bootstrapExtensions, name) {
				return Plan{}, fmt.Errorf("unsupported P0 extension %q", name)
			}
		}
	}
	base, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return Plan{}, err
	}
	base, err = filepath.EvalSymlinks(base)
	if err != nil {
		return Plan{}, err
	}
	if cfg.Output.Path == "" {
		return Plan{}, errors.New("output.path must be nonempty")
	}
	out, err := canonicalPath(resolve(base, cfg.Output.Path))
	if err != nil {
		return Plan{}, err
	}
	app := ""
	if cfg.Application.Path != "" {
		app, err = filepath.EvalSymlinks(resolve(base, cfg.Application.Path))
		if err != nil {
			return Plan{}, err
		}
		info, err := os.Stat(app)
		if err != nil {
			return Plan{}, err
		}
		if !info.IsDir() {
			return Plan{}, errors.New("application.path must be a directory")
		}
	}
	if cfg.Application.Embed && app == "" {
		return Plan{}, errors.New("application.path is required for embedding")
	}
	if app != "" && contains(app, out) {
		return Plan{}, errors.New("output.path must be outside application.path")
	}
	for _, pattern := range cfg.Application.Exclude {
		if _, err := filepath.Match(pattern, "test"); err != nil {
			return Plan{}, err
		}
	}
	plan := Plan{
		Cache: cfg.Build.Cache, Schema: 1, Backend: cfg.Build.Backend, Target: cfg.Target, PHP: release.Version,
		ZTS: cfg.PHP.ZTS, Extensions: cfg.Extensions, App: app, Embed: cfg.Application.Embed,
		Exclude: cfg.Application.Exclude, Output: out, Builder: builderImage, Runtime: runtimeImage,
	}
	if plan.Target == darwin {
		plan.Builder, plan.Runtime = "", ""
		for _, name := range plan.Extensions {
			if name == "" || strings.TrimSpace(name) != name {
				return Plan{}, fmt.Errorf("invalid PHP extension %q", name)
			}
		}
		plan.Steps = []NativeStep{{ID: "host-libphp"}, {ID: "frankenphp", Dependencies: []string{"host-libphp"}}}
	} else if plan.Backend == "native" {
		nodes, _, err := nativeNodes(plan, "")
		if err != nil {
			return Plan{}, err
		}
		for _, node := range nodes {
			plan.Steps = append(plan.Steps, NativeStep{ID: node.Recipe.ID, Dependencies: node.Recipe.Dependencies})
		}
	}
	return plan, nil
}

func resolve(base, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(base, path)
}

func canonicalPath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return resolved, nil
	}
	dir := filepath.Dir(path)
	if !os.IsNotExist(err) || dir == path {
		return "", err
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return "", fmt.Errorf("output path contains an unresolved symlink: %s", path)
	}
	parent, err := canonicalPath(dir)
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

func contains(base, path string) bool {
	rel, err := filepath.Rel(base, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func WriteJSON(w io.Writer, value any) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
