package native

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestCacheConcurrentWriters(t *testing.T) {
	nodes, err := Plan([]Recipe{{ID: "lib", Version: "1", Outputs: []string{"lib.a"}}}, Environment{})
	if err != nil {
		t.Fatal(err)
	}
	cache := &Cache{t.TempDir()}
	ctx := t.Context()
	var calls atomic.Int32
	build := func(_ context.Context, _ Node, _ map[string]string, output string) error {
		calls.Add(1)
		return os.WriteFile(filepath.Join(output, "lib.a"), []byte("artifact"), 0644)
	}
	var group sync.WaitGroup
	for i := 0; i < 2; i++ {
		workspace := t.TempDir()
		group.Go(func() {
			if err := Execute(ctx, nodes, 1, cache, workspace, io.Discard, build); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected one compiler invocation, got %d", got)
	}
}

func TestFailedDependencyBlocksBuild(t *testing.T) {
	nodes, err := Plan([]Recipe{
		{ID: "php", Version: "1", Outputs: []string{"libphp.a"}, Dependencies: []string{"lib"}},
		{ID: "lib", Version: "1", Outputs: []string{"lib.a"}},
	}, Environment{})
	if err != nil {
		t.Fatal(err)
	}
	cache := &Cache{t.TempDir()}
	compileError := errors.New("compiler failed")
	err = Execute(t.Context(), nodes, 2, cache, t.TempDir(), io.Discard,
		func(_ context.Context, n Node, _ map[string]string, output string) error {
			if n.Recipe.ID != "lib" {
				t.Error("dependent node was executed")
			}
			if err := os.WriteFile(filepath.Join(output, "lib.a"), []byte("partial"), 0644); err != nil {
				return err
			}
			return compileError
		})
	if !errors.Is(err, compileError) {
		t.Fatalf("expected compile failure, got %v", err)
	}
	failed := nodes[0]
	if _, err := os.Stat(filepath.Join(cache.Root, "v1", failed.Recipe.ID, failed.Key)); !os.IsNotExist(err) {
		t.Fatalf("failed build was cached: %v", err)
	}
}

func TestPlanRejectsCycle(t *testing.T) {
	_, err := Plan([]Recipe{
		{ID: "a", Version: "1", Outputs: []string{"artifact"}, Dependencies: []string{"b"}},
		{ID: "b", Version: "1", Outputs: []string{"artifact"}, Dependencies: []string{"a"}},
	}, Environment{})
	if err == nil {
		t.Fatal("cycle was accepted")
	}
}

func TestCacheRestoresContainedLinks(t *testing.T) {
	nodes, err := Plan([]Recipe{{ID: "lib", Version: "1", Outputs: []string{"versioned"}}}, Environment{})
	if err != nil {
		t.Fatal(err)
	}
	cache := &Cache{t.TempDir()}
	builder := func(_ context.Context, _ Node, _ map[string]string, output string) error {
		if err := os.WriteFile(filepath.Join(output, "versioned"), []byte("contents"), 0644); err != nil {
			return err
		}
		return os.Symlink("versioned", filepath.Join(output, "current"))
	}
	if err := Execute(t.Context(), nodes, 1, cache, t.TempDir(), io.Discard, builder); err != nil {
		t.Fatal(err)
	}
	restored := t.TempDir()
	if err := Execute(t.Context(), nodes, 1, cache, restored, io.Discard, func(context.Context, Node, map[string]string, string) error {
		return errors.New("unexpected cache miss")
	}); err != nil {
		t.Fatal(err)
	}
	target, err := os.Readlink(filepath.Join(restored, nodes[0].Key, "current"))
	if err != nil || target != "versioned" {
		t.Fatalf("relative link was not restored: %q, %v", target, err)
	}
}

func TestRestoreFinalArtifactWithoutDependencies(t *testing.T) {
	nodes, err := Plan([]Recipe{
		{ID: "lib", Version: "1", Outputs: []string{"lib.a"}},
		{ID: "frankenphp", Version: "1", Outputs: []string{"app"}, Dependencies: []string{"lib"}},
	}, Environment{})
	if err != nil {
		t.Fatal(err)
	}
	cache := &Cache{t.TempDir()}
	if err := Execute(t.Context(), nodes, 1, cache, t.TempDir(), io.Discard,
		func(_ context.Context, node Node, _ map[string]string, dir string) error {
			return os.WriteFile(filepath.Join(dir, node.Recipe.Outputs[0]), []byte("artifact"), 0755)
		}); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(cache.Root, "v1", "lib")); err != nil {
		t.Fatal(err)
	}
	final := nodes[1]
	dst := t.TempDir()
	if err := cache.Restore(t.Context(), final, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "app")); err != nil {
		t.Fatal(err)
	}
	missing := final
	missing.Key = "absent"
	if err := cache.Restore(t.Context(), missing, t.TempDir()); !errors.Is(err, ErrCacheMiss) {
		t.Fatalf("expected cache miss, got %v", err)
	}
	path := filepath.Join(cache.Root, "v1", final.Recipe.ID, final.Key, "output", "app")
	if err := os.WriteFile(path, []byte("corrupt"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := cache.Restore(t.Context(), final, t.TempDir()); err == nil || errors.Is(err, ErrCacheMiss) {
		t.Fatalf("expected integrity failure, got %v", err)
	}
}

func TestExecuteCancellationDiscardsCompletedCallback(t *testing.T) {
	nodes, err := Plan([]Recipe{
		{ID: "lib", Version: "1", Outputs: []string{"lib.a"}},
		{ID: "app", Version: "1", Outputs: []string{"app"}, Dependencies: []string{"lib"}},
	}, Environment{})
	if err != nil {
		t.Fatal(err)
	}
	for _, keepCache := range []bool{false, true} {
		var cache *Cache
		if keepCache {
			cache = &Cache{t.TempDir()}
		}
		ctx, cancel := context.WithCancel(t.Context())
		err := Execute(ctx, nodes, 1, cache, t.TempDir(), io.Discard,
			func(_ context.Context, node Node, _ map[string]string, dir string) error {
				if node.Recipe.ID != "lib" {
					t.Errorf("started dependent node %s after cancellation", node.Recipe.ID)
				}
				if err := os.WriteFile(filepath.Join(dir, node.Recipe.Outputs[0]), []byte("completed"), 0644); err != nil {
					return err
				}
				cancel()
				return nil
			})
		cancel()
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cache=%v: expected cancellation, got %v", keepCache, err)
		}
		if cache != nil {
			node := nodes[0]
			if err := cache.Restore(t.Context(), node, t.TempDir()); !errors.Is(err, ErrCacheMiss) {
				t.Fatalf("cancelled output entered the cache: %v", err)
			}
		}
	}
}

func TestProfileChangeInvalidatesOnlyDependentRecipes(t *testing.T) {
	recipes, php, libraries, err := Profile(phpReleases[DefaultPHPVersion], DefaultExtensions())
	if err != nil {
		t.Fatal(err)
	}
	recipes = append(recipes, FrankenPHP("pinned", "same-app", php.ID, libraries))
	before, err := Plan(recipes, Environment{"linux/amd64/glibc", "pinned"})
	if err != nil {
		t.Fatal(err)
	}
	for i := range recipes {
		if recipes[i].ID == "openssl" {
			recipes[i].Revision++
			break
		}
	}
	after, err := Plan(recipes, Environment{"linux/amd64/glibc", "pinned"})
	if err != nil {
		t.Fatal(err)
	}
	invalidated := map[string]bool{
		"openssl": true, "curl": true, "libpq": true, "php-profile": true, "frankenphp": true,
	}
	for i, node := range before {
		if (node.Key != after[i].Key) != invalidated[node.Recipe.ID] {
			t.Errorf("unexpected invalidation result for %s", node.Recipe.ID)
		}
	}
}

func TestCustomExtensionProfile(t *testing.T) {
	recipes, php, libraries, err := Profile(phpReleases[DefaultPHPVersion], []string{"bcmath", "pdo_pgsql", "zip"})
	if err != nil {
		t.Fatal(err)
	}
	for _, recipe := range recipes {
		switch recipe.ID {
		case "libpq", "libzip", "openssl", "zlib", "php-profile":
		default:
			t.Fatalf("unexpected recipe in custom profile: %s", recipe.ID)
		}
	}
	for _, dep := range []string{"libpq", "libzip", "openssl", "zlib"} {
		if !slices.Contains(libraries, dep) {
			t.Errorf("missing dependency %s", dep)
		}
	}
	var args []string
	for _, cmd := range php.Commands {
		args = append(args, cmd...)
	}
	for _, flag := range []string{"--enable-bcmath", "--enable-pdo", "--with-pdo-pgsql", "--with-zip"} {
		if !slices.Contains(args, flag) {
			t.Errorf("missing configure flag %s", flag)
		}
	}
	if slices.Contains(args, "--with-openssl") {
		t.Error("enabling libpq's OpenSSL library also enabled the unrequested PHP module")
	}
	if _, _, _, err := Profile(phpReleases[DefaultPHPVersion], []string{"unknown"}); err == nil {
		t.Fatal("unknown extension accepted")
	}
}

func TestPHPBootstrapConfigureFlags(t *testing.T) {
	for version, expected := range map[string]string{
		DefaultPHPVersion: "--with-pic",
		"8.6.0":           "--enable-pic",
	} {
		release, err := ResolvePHPVersion(version)
		if err != nil {
			t.Fatal(err)
		}
		flags := PHPBootstrap(release).Commands[0]
		for _, required := range []string{expected, "--disable-zend-signals"} {
			if !slices.Contains(flags, required) {
				t.Errorf("PHP %s configure is missing %s", version, required)
			}
		}
	}
}

func TestExtensionDependencies(t *testing.T) {
	release := phpReleases[DefaultPHPVersion]
	for _, tc := range []struct {
		extension string
		deps      []string
		flags     []string
	}{
		{"deepclone", []string{"deepclone-source"}, []string{"--enable-deepclone"}},
		{"redis", []string{"redis-source"}, []string{"--enable-redis", "--disable-redis-session"}},
		{"calendar", nil, []string{"--enable-calendar"}},
		{"mysqli", []string{"openssl", "zlib"}, []string{"--with-mysqli=mysqlnd", "--with-mysqlnd-ssl"}},
		{"pdo_mysql", []string{"openssl", "zlib"}, []string{"--enable-pdo", "--with-pdo-mysql=mysqlnd"}},
		{"gd", []string{"libjpeg", "libpng", "zlib"}, []string{"--enable-gd", "--with-jpeg"}},
		{"imagick", []string{"imagemagick", "imagick-source", "libjpeg", "libpng", "zlib"}, []string{"--with-imagick=" + dependencyRoot + "imagemagick"}},
		{"sqlite3", []string{"sqlite"}, []string{"--with-sqlite3"}},
		{"pdo_sqlite", []string{"sqlite"}, []string{"--enable-pdo", "--with-pdo-sqlite"}},
		{"simplexml", []string{"libxml2"}, []string{"--enable-simplexml", "--with-libxml"}},
		{"xmlreader", []string{"libxml2"}, []string{"--enable-xmlreader", "--enable-dom", "--with-libxml"}},
		{"xmlwriter", []string{"libxml2"}, []string{"--enable-xmlwriter", "--with-libxml"}},
		{"soap", []string{"libxml2"}, []string{"--enable-soap", "--with-libxml"}},
		{"apcu", []string{"apcu-source"}, []string{"--enable-apcu"}},
		{"memcached", []string{"libmemcached", "memcached-source", "zlib"}, []string{"--enable-memcached", "--disable-memcached-session"}},
		{"mongodb", []string{"mongodb-source", "openssl", "zlib"}, []string{"--enable-mongodb", "--with-mongodb-ssl=openssl"}},
		{"amqp", []string{"amqp-source", "librabbitmq", "openssl"}, []string{"--with-amqp", "--with-librabbitmq-dir"}},
		{"grpc", []string{"grpc-source", "zlib"}, []string{"--enable-grpc"}},
		{"protobuf", []string{"protobuf-source"}, []string{"--enable-protobuf"}},
		{"yaml", []string{"libyaml", "yaml-source"}, []string{"--with-yaml=" + dependencyRoot + "libyaml"}},
	} {
		t.Run(tc.extension, func(t *testing.T) {
			_, php, link, err := Profile(release, []string{tc.extension})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(php.Dependencies, tc.deps) {
				t.Fatalf("got dependencies %v, want %v", php.Dependencies, tc.deps)
			}
			if slices.ContainsFunc(link, func(id string) bool { return strings.HasSuffix(id, "-source") }) {
				t.Fatal("extension sources leaked into the link inputs")
			}
			for _, flag := range tc.flags {
				if !slices.ContainsFunc(php.Commands, func(command []string) bool {
					return slices.Contains(command, flag)
				}) {
					t.Errorf("missing configure flag %s", flag)
				}
			}
		})
	}
}
