package native

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Cache verifies complete artifacts and restores copies into per-build prefixes.
type Cache struct{ Root string }

func (cache *Cache) build(ctx context.Context, node Node, dst string, build func(string) error) (string, error) {
	if cache == nil {
		if err := buildOutput(node, dst, build); err != nil {
			return "cache disabled", err
		}
		if _, err := treeDigest(dst); err != nil {
			return "cache disabled", err
		}
		return "cache disabled", ctx.Err()
	}
	root := filepath.Join(cache.Root, "v1", node.Recipe.ID)
	if err := os.MkdirAll(root, 0700); err != nil {
		return "cache error", err
	}
	key := filepath.Join(root, node.Key)
	lock, err := acquire(ctx, key+".lock")
	if err != nil {
		return "cache lock", err
	}
	defer lock.Close()
	if err := restoreArtifact(key, node, dst); !errors.Is(err, ErrCacheMiss) {
		if err != nil {
			return "cache corrupt", err
		}
		return "cache hit", ctx.Err()
	}

	if err := buildOutput(node, dst, build); err != nil {
		return "cache miss", err
	}
	if err := ctx.Err(); err != nil {
		return "cache miss", err
	}
	tmp, err := os.MkdirTemp(root, ".partial-")
	if err != nil {
		return "cache miss", err
	}
	defer os.RemoveAll(tmp)
	content := filepath.Join(tmp, "output")
	if _, err := treeDigest(dst); err != nil {
		return "cache miss", err
	}
	if err := os.CopyFS(content, os.DirFS(dst)); err != nil {
		return "cache miss", err
	}
	checksum, err := treeDigest(content)
	if err != nil {
		return "cache miss", err
	}
	if err := os.WriteFile(filepath.Join(tmp, "sha256"), []byte(checksum), 0600); err != nil {
		return "cache miss", err
	}
	if err := ctx.Err(); err != nil {
		return "cache miss", err
	}
	return "cache miss", os.Rename(tmp, key)
}

// ErrCacheMiss means the requested artifact has no completed cache entry.
var ErrCacheMiss = errors.New("artifact cache miss")

// Restore reads a completed artifact without compiling or populating the cache.
func (cache *Cache) Restore(ctx context.Context, node Node, dst string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Writers publish immutable entries atomically. An unfinished entry is a miss.
	if err := restoreArtifact(filepath.Join(cache.Root, "v1", node.Recipe.ID, node.Key), node, dst); err != nil {
		return err
	}
	return ctx.Err()
}

func restoreArtifact(key string, node Node, dst string) error {
	info, err := os.Lstat(key)
	if os.IsNotExist(err) {
		return ErrCacheMiss
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("artifact entry is not a directory")
	}
	record, err := os.ReadFile(filepath.Join(key, "sha256"))
	if err != nil {
		return err
	}
	content := filepath.Join(key, "output")
	actual, err := treeDigest(content)
	if err != nil {
		return err
	}
	if actual != string(record) {
		return errors.New("artifact digest mismatch")
	}
	if err := checkOutputs(node, content); err != nil {
		return err
	}
	return os.CopyFS(dst, os.DirFS(content))
}

func buildOutput(node Node, dst string, build func(string) error) error {
	if err := os.Mkdir(dst, 0755); err != nil {
		return err
	}
	if err := build(dst); err != nil {
		return err
	}
	return checkOutputs(node, dst)
}

func checkOutputs(node Node, dir string) error {
	for _, output := range node.Recipe.Outputs {
		if !fs.ValidPath(output) || output == "." {
			return fmt.Errorf("invalid output %q", output)
		}
		info, err := os.Lstat(filepath.Join(dir, output))
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("expected nonempty regular output %s", output)
		}
	}
	return nil
}

func treeDigest(dir string) (string, error) {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.IsDir() {
			fmt.Fprintf(hash, "dir:%q\n", rel)
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil {
				return err
			}
			relative, err := filepath.Rel(root, resolved)
			if err != nil {
				return err
			}
			if filepath.IsAbs(target) || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
				return fmt.Errorf("cache link %s escapes its prefix", rel)
			}
			fmt.Fprintf(hash, "link:%q:%q\n", rel, target)
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported cache entry %s", rel)
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		content := sha256.New()
		if _, err := io.Copy(content, f); err != nil {
			return err
		}
		fmt.Fprintf(hash, "file:%q:%o:%x\n", rel, info.Mode().Perm(), content.Sum(nil))
		return nil
	})
	return fmt.Sprintf("%x", hash.Sum(nil)), err
}

func acquire(ctx context.Context, path string) (*os.File, error) {
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			lock.Close()
			return nil, err
		}
		err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return lock, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			lock.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}
