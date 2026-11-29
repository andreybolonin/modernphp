package build

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"modernphp/internal/native"
)

var bootstrapExtensions = []string{"filter", "session", "tokenizer"}
var profileExtensions = []string{"curl", "dom", "intl", "mbstring", "opcache", "openssl", "pcntl", "pdo", "pdo_pgsql", "redis", "sockets", "sodium", "xml", "zip"}

func nativeNodes(plan Plan, appDigest string) ([]native.Node, string, error) {
	php := native.PHPBootstrap()
	recipes := []native.Recipe{php}
	var dependencies []string
	if slices.Equal(plan.Extensions, profileExtensions) {
		recipes, php, dependencies = native.Profile()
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

func buildNative(ctx context.Context, plan Plan, dir, appDigest, output string, log io.Writer) (string, error) {
	root := os.Getenv("MODERNPHP_CACHE_DIR")
	if root == "" {
		cacheRoot, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		root = filepath.Join(cacheRoot, "modernphp")
	}
	var cache *native.Cache
	if plan.Cache {
		cache = &native.Cache{Root: filepath.Join(root, "artifacts")}
	}
	workspace := filepath.Join(dir, "native")
	if err := os.Mkdir(workspace, 0700); err != nil {
		return "", err
	}
	nodes, phpID, err := nativeNodes(plan, appDigest)
	if err != nil {
		return "", err
	}
	app := ""
	if plan.Embed {
		app = filepath.Join(dir, "app")
	}
	writer := &synchronizedWriter{log: log}
	compile := native.ContainerBuilder(filepath.Join(root, "sources"), plan.Cache, writer)
	link := native.LinkBuilder(app, phpID, plan.Cache, writer)
	err = native.Execute(ctx, nodes, 2, cache, workspace, writer,
		func(ctx context.Context, node native.Node, deps map[string]string, output string) error {
			if node.Recipe.ID == "frankenphp" {
				return link(ctx, node, deps, output)
			}
			return compile(ctx, node, deps, output)
		})
	if err != nil {
		return "", err
	}
	final := nodes[len(nodes)-1]
	return final.Key, os.CopyFS(output, os.DirFS(filepath.Join(workspace, final.Key)))
}
