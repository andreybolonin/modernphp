package native

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

const darwinSourceSHA256 = "e1d7a1cfbf8846cd4fe013fb515a6a2204d87af091c6204f49828ad6bc754826"

func LinkDarwin(ctx context.Context, revision, sources, workspace, app, phpIncludes, phpLinkFlags, bundle string, log io.Writer) error {
	url := "https://codeload.github.com/php/frankenphp/tar.gz/" + revision
	excluded := "frankenphp-" + revision + "/testdata/symlinks/public"
	recipe := Recipe{Source: url, SourceSHA256: darwinSourceSHA256, SourceExcludes: []string{excluded}}
	archive, err := fetchSource(ctx, sources, recipe)
	if err != nil {
		return fmt.Errorf("fetch FrankenPHP: %w", err)
	}
	source := filepath.Join(archive, "source.tar.gz")
	if err := checkTar(source, excluded); err != nil {
		return err
	}
	dir := filepath.Join(workspace, "frankenphp")
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	extract := exec.CommandContext(ctx, "tar", "--no-same-owner", "--strip-components=1", "--exclude="+excluded, "-xzf", source)
	extract.Dir, extract.Stderr = dir, log
	if err := extract.Run(); err != nil {
		return fmt.Errorf("extract FrankenPHP: %w", err)
	}
	embed := filepath.Join(workspace, "embed")
	if err := writeEmbedding(embed, app); err != nil {
		return err
	}
	for _, name := range []string{"app.tar", "app_checksum.txt"} {
		if err := os.Rename(filepath.Join(embed, name), filepath.Join(dir, name)); err != nil {
			return err
		}
	}

	build := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-trimpath",
		"-tags=nobrotli,nowatcher,nomercure", "-o", filepath.Join(bundle, "app"), "./frankenphp")
	build.Dir = filepath.Join(dir, "caddy")
	build.Env = append(build.Environ(), "GOOS=darwin", "GOARCH=arm64", "CGO_ENABLED=1",
		"GOTOOLCHAIN=local", "GOWORK=off", "GOFLAGS=",
		"CGO_CFLAGS="+phpIncludes+" -DFRANKENPHP_VERSION=1.14.0", "CGO_LDFLAGS="+phpLinkFlags)
	build.Stdout, build.Stderr = log, log
	if err := build.Run(); err != nil {
		return fmt.Errorf("link FrankenPHP for macOS: %w", err)
	}
	licenses := filepath.Join(bundle, "licenses")
	if err := os.Mkdir(licenses, 0755); err != nil {
		return err
	}
	license, err := os.ReadFile(filepath.Join(dir, "LICENSE"))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(licenses, "FrankenPHP.txt"), license, 0644)
}
