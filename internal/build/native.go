package build

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"modernphp/internal/native"
)

var bootstrapExtensions = []string{"filter", "session", "tokenizer"}

func nativeNodes(plan Plan, appDigest string) ([]native.Node, string, error) {
	release, err := native.ResolvePHPVersion(plan.PHP)
	if err != nil {
		return nil, "", err
	}
	php := native.PHPBootstrap(release)
	recipes := []native.Recipe{php}
	var dependencies []string
	if !slices.Equal(plan.Extensions, bootstrapExtensions) {
		var err error
		recipes, php, dependencies, err = native.Profile(release, plan.Extensions)
		if err != nil {
			return nil, "", err
		}
	}
	recipes = append(recipes, native.FrankenPHP(frankenRevision, appDigest, php.ID, dependencies))
	nodes, err := native.Plan(recipes, native.Environment{
		Target:    plan.Target.OS + "/" + plan.Target.Arch + "/" + plan.Target.Libc,
		Toolchain: plan.Builder,
	})
	return nodes, php.ID, err
}

type synchronizedWriter struct {
	mu  sync.Mutex
	log io.Writer
}

func (w *synchronizedWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.log.Write(data)
}

func buildNative(ctx context.Context, plan Plan, dir, appDigest, output string, mode buildMode, modules string, log io.Writer) (string, error) {
	root, err := cacheRoot()
	if err != nil {
		return "", err
	}
	var cache *native.Cache
	if plan.Cache {
		cache = &native.Cache{Root: filepath.Join(root, "artifacts")}
	}
	nodes, phpID, err := nativeNodes(plan, appDigest)
	if err != nil {
		return "", err
	}
	final := nodes[len(nodes)-1]
	if mode == offlineRestore {
		err := cache.Restore(ctx, final, output)
		switch {
		case errors.Is(err, native.ErrCacheMiss):
			return "", fmt.Errorf("offline cache miss for %s; build online with caching enabled first", final.Key)
		case err != nil:
			return "", fmt.Errorf("restore offline artifact %s: %w", final.Key, err)
		}
		fmt.Fprintln(log, "[frankenphp] offline cache hit")
		return final.Key, nil
	}
	workspace := filepath.Join(dir, "native")
	if err := os.Mkdir(workspace, 0700); err != nil {
		return "", err
	}
	app := ""
	if plan.Embed {
		app = filepath.Join(dir, "app")
	}
	writer := &synchronizedWriter{log: log}
	compile := native.ContainerBuilder(filepath.Join(root, "sources"), plan.Cache, writer)
	link := native.LinkBuilder(app, phpID, plan.Cache, writer)
	builder := func(ctx context.Context, node native.Node, deps map[string]string, output string) error {
		if node.Recipe.ID == "frankenphp" {
			return link(ctx, node, deps, output)
		}
		return compile(ctx, node, deps, output)
	}
	if mode == offlineCompile {
		builder = native.OfflineBuilder(filepath.Join(root, "sources"), modules, app, phpID, writer)
	}
	err = native.Execute(ctx, nodes, 2, cache, workspace, writer, builder)

	if err != nil {
		return "", err
	}
	return final.Key, os.CopyFS(output, os.DirFS(filepath.Join(workspace, final.Key)))
}

func cacheRoot() (string, error) {
	if root := os.Getenv("MODERNPHP_CACHE_DIR"); root != "" {
		return filepath.Abs(root)
	}
	root, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "modernphp"), nil
}

func Prepare(ctx context.Context, config string, plan Plan, log io.Writer) error {
	if err := CheckLock(config, plan); err != nil {
		return err
	}
	root, err := cacheRoot()
	if err != nil {
		return err
	}
	nodes, _, err := nativeNodes(plan, "")
	if err != nil {
		return err
	}
	for _, image := range []string{plan.Builder, plan.Runtime} {
		if err := native.PullImage(ctx, image, log); err != nil {
			return fmt.Errorf("prepare image %s: %w", image, err)
		}
	}
	for _, node := range nodes[:len(nodes)-1] {
		if err := native.PrepareSource(ctx, filepath.Join(root, "sources"), node.Recipe); err != nil {
			return fmt.Errorf("prepare %s source: %w", node.Recipe.ID, err)
		}
	}
	if err := native.PrepareModules(ctx, filepath.Join(root, "modules"), nodes[len(nodes)-1], log); err != nil {
		return fmt.Errorf("prepare Go modules: %w", err)
	}
	fmt.Fprintln(log, "offline build inputs prepared")
	return nil
}

func checkPrepared(ctx context.Context, plan Plan) (string, error) {
	root, err := cacheRoot()
	if err != nil {
		return "", err
	}
	nodes, _, err := nativeNodes(plan, "")
	if err != nil {
		return "", err
	}
	var problems []error
	for _, image := range []string{plan.Builder, plan.Runtime} {
		if err := native.CheckLocalImage(ctx, image); err != nil {
			problems = append(problems, fmt.Errorf("local image %s: %w", image, err))
		}
	}
	for _, node := range nodes[:len(nodes)-1] {
		if err := native.CheckPreparedSource(filepath.Join(root, "sources"), node.Recipe); err != nil {
			problems = append(problems, fmt.Errorf("%s source: %w", node.Recipe.ID, err))
		}
	}
	proxy, err := native.PreparedModules(filepath.Join(root, "modules"), nodes[len(nodes)-1])
	if err != nil {
		problems = append(problems, fmt.Errorf("Go module proxy: %w", err))
	}
	if err := errors.Join(problems...); err != nil {
		return "", fmt.Errorf("missing or invalid offline inputs (run modernphp prepare --locked):\n%w", err)
	}
	return proxy, nil
}
