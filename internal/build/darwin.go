package build

import (
	"context"
	"debug/macho"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"modernphp/internal/native"
)

func darwinPHPConfig(ctx context.Context, plan Plan, log io.Writer) (string, string, error) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		return "", "", errors.New("darwin/arm64 builds require a native Apple Silicon Mac")
	}
	for _, tool := range []string{"go", "clang", "pkg-config", "tar"} {
		if _, err := exec.LookPath(tool); err != nil {
			return "", "", fmt.Errorf("darwin/arm64 requires %s: %w", tool, err)
		}
	}
	config := os.Getenv("MODERNPHP_PHP_CONFIG")
	if config == "" {
		config = "php-config"
	}
	php, err := phpConfigValue(ctx, config, "--php-binary")
	if err != nil {
		return "", "", err
	}
	if _, err := probeLocalPHP(ctx, plan, php, nil, log); err != nil {
		return "", "", fmt.Errorf("check PHP selected by %s (set MODERNPHP_PHP_CONFIG to a matching ZTS embed installation): %w", config, err)
	}
	prefix, err := phpConfigValue(ctx, config, "--prefix")
	if err != nil {
		return "", "", err
	}
	libDir := filepath.Join(prefix, "lib")
	if !hasEmbedLibrary(libDir) {
		return "", "", fmt.Errorf("PHP embed library missing in %s (expected libphp.dylib or libphp.a)", libDir)
	}
	if err := exec.CommandContext(ctx, "pkg-config", "--exists", "libxml-2.0").Run(); err != nil {
		return "", "", fmt.Errorf("pkg-config cannot find libxml-2.0: %w", err)
	}
	return config, libDir, nil
}

func phpConfigValue(ctx context.Context, config, flag string) (string, error) {
	out, err := exec.CommandContext(ctx, config, flag).Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", config, flag, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func buildDarwin(ctx context.Context, plan Plan, workspace, bundle string, log io.Writer) error {
	config, libDir, err := darwinPHPConfig(ctx, plan, log)
	if err != nil {
		return err
	}
	includes, err := phpConfigValue(ctx, config, "--includes")
	if err != nil {
		return err
	}
	flags, err := phpConfigValue(ctx, config, "--ldflags")
	if err != nil {
		return err
	}
	libs, err := phpConfigValue(ctx, config, "--libs")
	if err != nil {
		return err
	}
	sources := filepath.Join(workspace, "sources")
	if plan.Cache {
		cache, err := cacheRoot()
		if err != nil {
			return err
		}
		sources = filepath.Join(cache, "sources")
	}
	app := ""
	if plan.Embed {
		app = filepath.Join(workspace, "app")
	}
	link := strconv.Quote("-L"+libDir) + " " + strconv.Quote("-Wl,-rpath,"+libDir) + " " + flags + " " + libs
	return native.LinkDarwin(ctx, frankenRevision, sources, workspace, app, includes, link, bundle, log)
}

func hasEmbedLibrary(dir string) bool {
	for _, name := range []string{"libphp.dylib", "libphp.a"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

func probeLocalPHP(ctx context.Context, plan Plan, binary string, args []string, log io.Writer) (Runtime, error) {
	file, err := os.CreateTemp("", "modernphp-probe-*.php")
	if err != nil {
		return Runtime{}, err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.WriteString(probe)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return Runtime{}, err
	}
	cmd := exec.CommandContext(ctx, binary, append(args, file.Name())...)
	cmd.Stderr = log
	out, err := cmd.Output()
	if err != nil {
		return Runtime{}, fmt.Errorf("run PHP probe: %w", err)
	}
	return parseRuntime(plan, out)
}

func checkMachO(path string) ([]string, error) {
	binary, err := macho.Open(path)
	if err != nil {
		return nil, err
	}
	defer binary.Close()
	if binary.Cpu != macho.CpuArm64 || binary.Type != macho.TypeExec {
		return nil, errors.New("expected a macOS arm64 Mach-O executable")
	}
	return binary.ImportedLibraries()
}
