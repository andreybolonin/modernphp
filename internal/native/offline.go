package native

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const offlineInput = "/modernphp-input"

func PullImage(ctx context.Context, image string, log io.Writer) error {
	cmd := exec.CommandContext(ctx, "docker", "pull", "--platform", "linux/amd64", image)
	cmd.Stdout, cmd.Stderr = log, log
	return cmd.Run()
}

func CheckLocalImage(ctx context.Context, image string) error {
	return exec.CommandContext(ctx, "docker", "image", "inspect", image).Run()
}

func PrepareSource(ctx context.Context, root string, recipe Recipe) error {
	archive, err := fetchSource(ctx, root, recipe)
	if err != nil {
		return err
	}
	return checkTar(filepath.Join(archive, "source.tar.gz"), recipe.SourceExcludes...)
}

func CheckPreparedSource(root string, recipe Recipe) error {
	archive := filepath.Join(root, recipe.SourceSHA256, "source.tar.gz")
	if err := verifySource(archive, recipe.SourceSHA256); err != nil {
		return err
	}
	return checkTar(archive, recipe.SourceExcludes...)
}

// PrepareModules exports a file-based Go module proxy from the pinned Caddy
// graph. No compiled output is included.
func PrepareModules(ctx context.Context, root string, node Node, log io.Writer) error {
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	entry := filepath.Join(root, node.Key)
	lock, err := acquire(ctx, entry+".lock")
	if err != nil {
		return err
	}
	defer lock.Close()
	if _, err := os.Lstat(entry); err == nil {
		_, err := PreparedModules(root, node)
		return err
	} else if !os.IsNotExist(err) {
		return err
	}

	tmp, err := os.MkdirTemp(root, ".prepare-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := writeModuleChecksums(tmp, node); err != nil {
		return err
	}
	script := fmt.Sprintf(`set -eu
cd /go/src/app
test "$(git rev-parse HEAD)" = "%s"
sha256sum -c /modernphp-input/module-checksums
export PATH="/opt/spc-pkgroot/go-xcaddy/bin:$PATH" GOTOOLCHAIN=local GOWORK=off CGO_ENABLED=1 GOMODCACHE=/tmp/modernphp-gomod
cd caddy
go list -mod=readonly -deps -tags=nobrotli,nowatcher,nomercure ./frankenphp >/dev/null
go mod verify
(cd .. && sha256sum -c /modernphp-input/module-checksums)
`, node.Recipe.Version)
	proxy := filepath.Join(tmp, "proxy")
	if err := runRecipeContainer(ctx, node, tmp, "bridge", script, "/tmp/modernphp-gomod/cache/download", proxy, log); err != nil {
		return err
	}
	checksum, err := treeDigest(proxy)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, "sha256"), []byte(checksum), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, entry)
}

func PreparedModules(root string, node Node) (string, error) {
	entry := filepath.Join(root, node.Key)
	record, err := os.ReadFile(filepath.Join(entry, "sha256"))
	if err != nil {
		return "", err
	}
	proxy := filepath.Join(entry, "proxy")
	actual, err := treeDigest(proxy)
	if err != nil {
		return "", err
	}
	if actual != string(record) {
		return "", errors.New("prepared Go module proxy digest mismatch")
	}
	return proxy, nil
}

func OfflineBuilder(sources, modules, app, phpID string, log io.Writer) Builder {
	return func(ctx context.Context, node Node, deps map[string]string, output string) error {
		ctx, cancel := context.WithTimeout(ctx, time.Hour)
		defer cancel()
		dir, err := os.MkdirTemp("", "modernphp-offline-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		for _, dep := range node.Recipe.Dependencies {
			if err := os.CopyFS(filepath.Join(dir, "deps", dep), os.DirFS(deps[dep])); err != nil {
				return err
			}
		}

		var script strings.Builder
		script.WriteString("set -eu\n")
		if len(deps) != 0 {
			script.WriteString("mkdir -p /opt/modernphp/deps\ncp -a /modernphp-input/deps/. /opt/modernphp/deps/\n")
		}
		install := node.Recipe.InstallPath
		if node.Recipe.ID == "frankenphp" {
			if err := writeModuleChecksums(dir, node); err != nil {
				return err
			}
			if err := writeEmbedding(filepath.Join(dir, "embed"), app); err != nil {
				return err
			}
			if err := os.CopyFS(filepath.Join(dir, "modules"), os.DirFS(modules)); err != nil {
				return err
			}
			script.WriteString(`cd /go/src/app
cp /modernphp-input/embed/app.tar /modernphp-input/embed/app_checksum.txt ./
cp /modernphp-input/module-checksums /tmp/modernphp-module-checksums
export GOPROXY=file:///modernphp-input/modules GOSUMDB=off GOMODCACHE=/tmp/modernphp-gomod GOCACHE=/tmp/modernphp-gobuild
`)
			fmt.Fprintf(&script, linkScript, node.Recipe.Version, phpID)
			install = "/out"
		} else {
			archive := filepath.Join(sources, node.Recipe.SourceSHA256, "source.tar.gz")
			if err := os.CopyFS(filepath.Join(dir, "source"), os.DirFS(filepath.Dir(archive))); err != nil {
				return err
			}
			copied := filepath.Join(dir, "source", "source.tar.gz")
			if err := verifySource(copied, node.Recipe.SourceSHA256); err != nil {
				return err
			}
			if err := checkTar(copied, node.Recipe.SourceExcludes...); err != nil {
				return err
			}
			script.WriteString("mkdir -p /src\ncd /src\n")
			for _, argv := range append([][]string{sourceExtract(node.Recipe, "/modernphp-input/source/source.tar.gz")}, node.Recipe.Commands...) {
				for i, arg := range argv {
					if i > 0 {
						script.WriteByte(' ')
					}
					script.WriteString("'" + strings.ReplaceAll(arg, "'", "'\"'\"'") + "'")
				}
				script.WriteByte('\n')
			}
		}
		return runRecipeContainer(ctx, node, dir, "none", script.String(), install, output, log)
	}
}

// Use docker create/start/cp so the daemon never resolves an image remotely
// during an offline build and only a read-only input directory is mounted.
func runRecipeContainer(ctx context.Context, node Node, input, network, script, install, output string, log io.Writer) error {
	var mount strings.Builder
	writer := csv.NewWriter(&mount)
	if err := writer.Write([]string{"type=bind", "source=" + input, "target=" + offlineInput, "readonly"}); err != nil {
		return err
	}
	writer.Flush()
	create := exec.CommandContext(ctx, "docker", "create", "--pull=never", "--platform", "linux/amd64",
		"--network", network, "--user", "0:0", "--mount", strings.TrimSuffix(mount.String(), "\n"),
		"--entrypoint", "/bin/sh", node.Environment.Toolchain, "-c", script)
	create.Stderr = log
	id, err := create.Output()
	if err != nil {
		return fmt.Errorf("create %s container: %w", node.Recipe.ID, err)
	}
	container := strings.TrimSpace(string(id))
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = exec.CommandContext(cleanup, "docker", "rm", "-f", container).Run()
	}()
	start := exec.CommandContext(ctx, "docker", "start", "-a", container)
	start.Stdout, start.Stderr = log, log
	if err := start.Run(); err != nil {
		return fmt.Errorf("run %s recipe: %w", node.Recipe.ID, err)
	}
	if err := os.MkdirAll(output, 0755); err != nil {
		return err
	}
	copy := exec.CommandContext(ctx, "docker", "cp", container+":"+install+"/.", output)
	copy.Stdout, copy.Stderr = log, log
	return copy.Run()
}
