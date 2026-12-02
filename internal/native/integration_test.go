package native

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestPHPBootstrapDocker(t *testing.T) {
	testRecipeDocker(t, PHPBootstrap(phpReleases[DefaultPHPVersion]))
}

func TestZlibDocker(t *testing.T) {
	testRecipeDocker(t, Zlib())
}

func TestLibzipDocker(t *testing.T) {
	testRecipeDocker(t, Libzip(), Zlib())
}

func testRecipeDocker(t *testing.T, recipes ...Recipe) {
	t.Helper()
	if os.Getenv("MODERNPHP_NATIVE_INTEGRATION") != "1" {
		t.Skip("set MODERNPHP_NATIVE_INTEGRATION=1 to compile a native recipe")
	}
	const image = "docker.io/dunglas/frankenphp@sha256:38a1294ebf2f759573810eb0b347f680041a8bf69ff7bf2a504a1368083d5790"
	ctx := t.Context()
	root := t.TempDir()
	nodes, err := Plan(recipes, Environment{"linux/amd64/glibc", image})
	if err != nil {
		t.Fatal(err)
	}
	cache := &Cache{filepath.Join(root, "artifact-cache")}
	run := func(name string, builder Builder) {
		t.Helper()
		workspace := filepath.Join(root, name)
		if err := os.Mkdir(workspace, 0700); err != nil {
			t.Fatal(err)
		}
		if err := Execute(ctx, nodes, 1, cache, workspace, os.Stderr, builder); err != nil {
			t.Fatal(err)
		}
	}
	run("cold", ContainerBuilder(filepath.Join(root, "source-cache"), false, os.Stderr))
	run("warm", func(context.Context, Node, map[string]string, string) error {
		t.Error("warm cache hit invoked the native compiler")
		return nil
	})
}

func TestCacheInvalidation(t *testing.T) {
	rec := func(id string, deps ...string) Recipe {
		return Recipe{ID: id, Version: "1", Outputs: []string{"artifact"}, Dependencies: deps}
	}
	recipes := []Recipe{rec("php", "lib"), rec("lib"), rec("independent")}
	first, err := Plan(recipes, Environment{"linux/amd64/glibc", "gcc"})
	if err != nil {
		t.Fatal(err)
	}
	recipes[1].Revision++
	second, err := Plan(recipes, Environment{"linux/amd64/glibc", "gcc"})
	if err != nil {
		t.Fatal(err)
	}
	for i := range first {
		if (first[i].Key == second[i].Key) != (first[i].Recipe.ID == "independent") {
			t.Fatalf("unexpected invalidation for %s", first[i].Recipe.ID)
		}
	}
	cache := &Cache{t.TempDir()}
	compile := func(_ context.Context, n Node, deps map[string]string, output string) error {
		for _, path := range deps {
			if _, err := os.Stat(filepath.Join(path, "artifact")); err != nil {
				return err
			}
		}
		return os.WriteFile(filepath.Join(output, "artifact"), []byte(n.Key), 0644)
	}
	if err := Execute(t.Context(), first, 2, cache, t.TempDir(), io.Discard, compile); err != nil {
		t.Fatal(err)
	}
	const filename = "artifact"
	for _, n := range first {
		if err := os.WriteFile(filepath.Join(cache.Root, "v1", n.Recipe.ID, n.Key, "output", filename), []byte("corrupt"), 0644); err != nil {
			t.Fatal(err)
		}
		break
	}
	if err := Execute(t.Context(), first, 2, cache, t.TempDir(), io.Discard, compile); err == nil {
		t.Fatal("corrupt cache hit was accepted")
	}
}

func TestFrankenPHPBootstrapDocker(t *testing.T) {
	if os.Getenv("MODERNPHP_NATIVE_INTEGRATION") != "1" {
		t.Skip("set MODERNPHP_NATIVE_INTEGRATION=1 to link the bootstrap")
	}
	const image = "docker.io/dunglas/frankenphp@sha256:38a1294ebf2f759573810eb0b347f680041a8bf69ff7bf2a504a1368083d5790"
	const revision = "30c6bb778ebbb56d7dceb939993160210fba01b2"
	php := PHPBootstrap(phpReleases[DefaultPHPVersion])
	app, err := filepath.Abs("../../fixtures/php")
	if err != nil {
		t.Fatal(err)
	}
	sum, err := treeDigest(app)
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := Plan([]Recipe{php, FrankenPHP(revision, sum, php.ID, nil)}, Environment{"linux/amd64/glibc", image})
	if err != nil {
		t.Fatal(err)
	}
	sources := t.TempDir()
	cache := &Cache{t.TempDir()}
	workspace := t.TempDir()
	lib, link := ContainerBuilder(sources, false, os.Stderr), LinkBuilder(app, php.ID, true, os.Stderr)
	if err := Execute(t.Context(), nodes, 1, cache, workspace, os.Stderr,
		func(ctx context.Context, node Node, deps map[string]string, output string) error {
			if node.Recipe.ID == "frankenphp" {
				return link(ctx, node, deps, output)
			}
			return lib(ctx, node, deps, output)
		}); err != nil {
		t.Fatal(err)
	}
}
