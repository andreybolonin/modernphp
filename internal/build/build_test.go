package build

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestConfig(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(root, "fixture")
	if err := os.Mkdir(app, 0755); err != nil {
		t.Fatal(err)
	}
	base := "application: {path: fixture}\n"
	for _, tc := range []struct{ name, config, errorText string }{
		{"defaults", base, ""},
		{"unknown", base + "build: {unsupported: true}\n", "field unsupported not found"},
		{"unsupported", base + "build: {backend: upstream}\nextensions: [redis]\n", "unsupported P0 extension"},
		{"duplicate", base + "extensions: [filter, filter]\n", "duplicate extension"},
		{"second document", base + "---\n{}", "exactly one YAML document"},
		{"recursive output", base + "output: {path: fixture/dist}\n", "outside application.path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(root, "modernphp.yaml")
			writeFile(t, path, tc.config)
			plan, err := Load(path)
			if tc.errorText != "" {
				if err == nil || !strings.Contains(err.Error(), tc.errorText) {
					t.Fatalf("expected %q, got %v", tc.errorText, err)
				}
				return
			}
			if err != nil || plan.App != app || !plan.ZTS {
				t.Fatalf("unexpected plan %+v, error %v", plan, err)
			}
			if _, err := os.Stat(plan.Output); !os.IsNotExist(err) {
				t.Fatalf("planning changed output: %v", err)
			}
		})
	}
}

func TestDarwinTargetUsesHostPHP(t *testing.T) {
	path := filepath.Join(t.TempDir(), "modernphp.yaml")
	writeFile(t, path, "target: {os: darwin, arch: arm64}\napplication: {embed: false}\nextensions: [redis]\n")
	plan, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Target != (Target{"frankenphp", "darwin", "arm64", "libsystem"}) ||
		plan.Builder != "" || plan.Runtime != "" || len(plan.Steps) != 2 || plan.Steps[0].ID != "host-libphp" {
		t.Fatalf("unexpected macOS plan: %+v", plan)
	}
	if _, err := WriteLock(path, plan); err == nil {
		t.Fatal("created a lockfile for host PHP")
	}
	if _, err := LoadBackend(path, "upstream"); err == nil {
		t.Fatal("accepted the Linux upstream backend for macOS")
	}
}

func TestStage(t *testing.T) {
	app := t.TempDir()
	root := t.TempDir()
	writeFile(t, filepath.Join(app, "index.php"), "one")
	secret := filepath.Join(app, ".env")
	writeFile(t, secret, "secret")
	plan := Plan{App: app, Embed: true}
	if _, err := stage(plan, filepath.Join(root, "secret")); err == nil {
		t.Fatal("credential file was accepted")
	}
	plan.Exclude = []string{".env"}
	first, err := stage(plan, filepath.Join(root, "first"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := stage(plan, filepath.Join(root, "second"))
	if err != nil || first != second {
		t.Fatalf("unstable digest %s: %v", second, err)
	}
	writeFile(t, filepath.Join(app, "index.php"), "two")
	third, err := stage(plan, filepath.Join(root, "third"))
	if err != nil || first == third {
		t.Fatalf("unchanged digest %s: %v", third, err)
	}
	if err := os.Symlink(secret, filepath.Join(app, "alias")); err != nil {
		t.Fatal(err)
	}
	if _, err := stage(plan, filepath.Join(root, "link")); err == nil {
		t.Fatal("symlink was accepted")
	}
}

func TestPublish(t *testing.T) {
	root := t.TempDir()
	makeStage := func(name string) string {
		path := filepath.Join(root, name)
		if err := os.Mkdir(path, 0755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(path, "app"), name)
		writeFile(t, filepath.Join(path, "manifest.json"), name)
		return path
	}
	first, second := makeStage("first"), makeStage("second")
	var group sync.WaitGroup
	for _, candidate := range []string{first, second} {
		group.Go(func() {
			if err := publish(context.Background(), candidate, root); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	current := filepath.Join(root, "current")
	generation, err := os.Readlink(current)
	if err != nil {
		t.Fatal(err)
	}
	for _, member := range []string{"app", "manifest.json"} {
		content, err := os.ReadFile(filepath.Join(root, generation, member))
		if err != nil || "generation-"+string(content) != generation {
			t.Fatalf("inconsistent published member %s: %v", member, err)
		}
	}
	third := makeStage("third")
	// Force an error after the stage has moved into a generation.
	writeFile(t, filepath.Join(root, "generation-third.link"), "collision")
	if err := publish(context.Background(), third, root); err == nil {
		t.Fatal("publication did not fail")
	}
	if got, err := os.Readlink(current); err != nil || got != generation {
		t.Fatalf("previous generation changed: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, "generation-third")); !os.IsNotExist(err) {
		t.Fatalf("failed generation was left behind: %v", err)
	}
	cancelled := makeStage("cancelled")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := publish(ctx, cancelled, root); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancelled publication, got %v", err)
	}
	if got, err := os.Readlink(current); err != nil || got != generation {
		t.Fatalf("cancelled publication changed previous generation: %q, %v", got, err)
	}
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestNativeApplicationChangesOnlyLinkKey(t *testing.T) {
	plan := Plan{
		Target:  Target{"frankenphp", "linux", "amd64", "glibc"},
		Builder: builderImage, PHP: pinnedPHP, Extensions: []string{"pdo_pgsql", "zip"},
	}
	first, _, err := nativeNodes(plan, "original")
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := nativeNodes(plan, "edited")
	if err != nil {
		t.Fatal(err)
	}
	for i, node := range first {
		if (node.Key != second[i].Key) != (node.Recipe.ID == "frankenphp") {
			t.Fatalf("unexpected application cache invalidation for %s", node.Recipe.ID)
		}
	}
}

func TestLockTracksBuildInputs(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "app")
	if err := os.Mkdir(app, 0755); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(root, "modernphp.yaml")
	writeFile(t, config, "application: {path: app}\n")
	plan, err := Load(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckLock(config, plan); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing lock should be rejected, got %v", err)
	}
	path, err := WriteLock(config, plan)
	if err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(app, "index.php"), "<?php echo 'updated';")
	plan.Cache = false
	plan.Output = filepath.Join(root, "different-output")
	if err := CheckLock(config, plan); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteLock(config, plan); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(first, second) {
		t.Fatalf("lockfile changed for app-only inputs: %v", err)
	}
	plan.Embed = false
	if err := CheckLock(config, plan); err == nil || !strings.Contains(err.Error(), "drift in embed") {
		t.Fatalf("expected embedding drift, got %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(first, got) {
		t.Fatalf("drift check rewrote the lockfile: %v", err)
	}
}

func TestOfflineCompilationReportsMissingInputs(t *testing.T) {
	root := t.TempDir()
	t.Setenv("MODERNPHP_CACHE_DIR", filepath.Join(root, "cache"))
	docker := filepath.Join(root, "docker")
	writeFile(t, docker, "#!/bin/sh\n[ \"$1 $2\" = \"image inspect\" ]\n")
	if err := os.Chmod(docker, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	config := filepath.Join(root, "modernphp.yaml")
	writeFile(t, config, "application: {embed: false}\n")
	plan, err := Load(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := WriteLock(config, plan); err != nil {
		t.Fatal(err)
	}
	err = BuildOffline(t.Context(), config, plan, true, io.Discard)
	if err == nil {
		t.Fatal("offline compile unexpectedly started without prepared inputs")
	}
	for _, message := range []string{"missing or invalid offline inputs", "php-profile source", "zlib source", "Go module proxy"} {
		if !strings.Contains(err.Error(), message) {
			t.Errorf("missing diagnostic %q in %v", message, err)
		}
	}
	if _, err := os.Stat(plan.Output); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preflight modified the output: %v", err)
	}
}

func TestExactPHPVersionControlsPlanAndLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "modernphp.yaml")
	configure := func(version, extensions string) {
		t.Helper()
		writeFile(t, path, "php: {version: '"+version+"'}\napplication: {embed: false}\nextensions: ["+extensions+"]\n")
	}
	configure("8.5.13", "bcmath")
	before, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	first, _, err := nativeNodes(before, "unchanged")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := WriteLock(path, before); err != nil {
		t.Fatal(err)
	}
	configure("8.6.0", "bcmath")
	after, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := nativeNodes(after, "unchanged")
	if err != nil {
		t.Fatal(err)
	}
	if after.PHP != "8.6.0" || second[0].Recipe.Version != after.PHP {
		t.Fatalf("selected version did not reach the recipe: %s %s", after.PHP, second[0].Recipe.Version)
	}
	if first[0].Recipe.SourceSHA256 == second[0].Recipe.SourceSHA256 || first[0].Key == second[0].Key ||
		first[len(first)-1].Key == second[len(second)-1].Key {
		t.Fatal("PHP version change did not invalidate PHP and FrankenPHP")
	}
	if err := CheckLock(path, after); err == nil || !strings.Contains(err.Error(), "drift in PHP") {
		t.Fatalf("expected PHP version drift, got %v", err)
	}
	configure("8.6.0", "redis")
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), `extension "redis" is unavailable for PHP 8.6.0`) {
		t.Fatalf("expected version-specific extension rejection, got %v", err)
	}
	configure("8.6", "")
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "unsupported PHP version") {
		t.Fatalf("expected unknown version rejection, got %v", err)
	}
}
