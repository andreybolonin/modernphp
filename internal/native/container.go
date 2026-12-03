package native

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ContainerBuilder runs recipe commands directly in a pinned toolchain.
func ContainerBuilder(sources string, useDockerCache bool, log io.Writer) Builder {
	return func(ctx context.Context, node Node, deps map[string]string, output string) error {
		ctx, cancel := context.WithTimeout(ctx, time.Hour)
		defer cancel()
		dir, err := os.MkdirTemp("", "modernphp-native-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)

		platform := strings.TrimSuffix(node.Environment.Target, "/glibc")
		if node.Environment.Target != platform+"/glibc" || (platform != "linux/amd64" && platform != "linux/arm64") {
			return errors.New("unsupported native toolchain target")
		}
		image := node.Environment.Toolchain
		archive, err := fetchSource(ctx, sources, node.Recipe)
		if err != nil {
			return err
		}
		if err := checkTar(filepath.Join(archive, "source.tar.gz"), node.Recipe.SourceExcludes...); err != nil {
			return err
		}
		if err := os.CopyFS(filepath.Join(dir, "input"), os.DirFS(archive)); err != nil {
			return err
		}
		if strings.TrimSpace(node.Recipe.InstallPath) == "" {
			return errors.New("recipe has no install path")
		}
		var recipe strings.Builder
		fmt.Fprintf(&recipe, "FROM %s AS build\nWORKDIR /src\nCOPY input/source.tar.gz /tmp/source.tar.gz\n", image)

		extract, err := json.Marshal(sourceExtract(node.Recipe, "/tmp/source.tar.gz"))
		if err != nil {
			return err
		}
		fmt.Fprintf(&recipe, "RUN %s\n", extract)
		for _, dep := range node.Recipe.Dependencies {
			if err := os.CopyFS(filepath.Join(dir, "deps", dep), os.DirFS(deps[dep])); err != nil {
				return err
			}
			fmt.Fprintf(&recipe, "COPY deps/%s/ /opt/modernphp/deps/%s/\n", dep, dep)
		}
		for _, argv := range node.Recipe.Commands {
			line, err := json.Marshal(argv)
			if err != nil {
				return err
			}
			fmt.Fprintf(&recipe, "RUN %s\n", line)
		}
		fmt.Fprintf(&recipe, "FROM scratch\nCOPY --from=build %s/ /\n", node.Recipe.InstallPath)
		if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(recipe.String()), 0600); err != nil {
			return err
		}
		args := []string{"buildx", "build", "--platform", platform, "--network", "none",
			"--progress", "plain", "--output", "type=local,dest=" + output}
		if !useDockerCache {
			args = append(args, "--no-cache")
		}
		cmd := exec.CommandContext(ctx, "docker", append(args, dir)...)
		stepLog, err := os.OpenFile(output+".log", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer stepLog.Close()
		writer := io.MultiWriter(log, stepLog)
		cmd.Stdout, cmd.Stderr = writer, writer
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("native toolchain: %w (log: %s)", err, stepLog.Name())
		}
		return nil
	}
}

func fetchSource(ctx context.Context, root string, recipe Recipe) (string, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	path := filepath.Join(root, recipe.SourceSHA256)
	lock, err := acquire(ctx, path+".lock")
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if _, err := os.Lstat(path); err == nil {
		return path, verifySource(filepath.Join(path, "source.tar.gz"), recipe.SourceSHA256)
	} else if !os.IsNotExist(err) {
		return "", err
	}

	tmp, err := os.MkdirTemp(root, ".download-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	dest := filepath.Join(tmp, "source.tar.gz")
	client := &http.Client{Timeout: 12 * time.Minute}
	for attempt := range 3 {
		retry, err := downloadSource(ctx, client, recipe.Source, dest)
		if err == nil {
			if err := verifySource(dest, recipe.SourceSHA256); err != nil {
				return "", err
			}
			return path, os.Rename(tmp, path)
		}
		if !retry || attempt == 2 {
			return "", err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Duration(attempt+1) * time.Second):
		}
	}
	panic("unreachable")
}

func downloadSource(ctx context.Context, client *http.Client, url, dest string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return ctx.Err() == nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500,
			fmt.Errorf("download source: %s", resp.Status)
	}
	file, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return false, err
	}
	const limit = 128 << 20
	size, copyErr := io.Copy(file, io.LimitReader(resp.Body, limit+1))
	closeErr := file.Close()
	if copyErr != nil {
		return ctx.Err() == nil, copyErr
	}
	if closeErr != nil {
		return false, closeErr
	}
	if size > limit {
		return false, errors.New("source archive exceeds size limit")
	}
	return false, nil
}

func verifySource(path, want string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return err
	}
	if fmt.Sprintf("%x", hash.Sum(nil)) != want {
		return errors.New("source SHA-256 mismatch")
	}
	return nil
}
