package build

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/elf"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"modernphp/internal/native"
)

const dockerfile = `FROM %s AS builder
WORKDIR /go/src/app
COPY app/ /modernphp-app/
COPY download-options.yaml /modernphp-download-options.yaml
RUN sed -i '/^download-options:$/r /modernphp-download-options.yaml' craft.yml
RUN ["/usr/bin/env","PHP_VERSION=%s","PHP_EXTENSIONS=%s","PHP_EXTENSION_LIBS=watcher","LIBC=gnu","EMBED=%s","./build-static.sh"]
RUN mkdir -p /modernphp-out/licenses && \
    cp dist/frankenphp-linux-x86_64 /modernphp-out/app && \
    cp LICENSE /modernphp-out/licenses/FrankenPHP.txt && \
    dist/frankenphp-linux-x86_64 build-info > /modernphp-out/licenses/build-info.txt && \
    find dist/source -type f \( -iname 'license*' -o -iname 'copying*' -o -iname 'notice*' \) -exec cp --parents -t /modernphp-out/licenses {} +
FROM scratch
COPY --from=builder /modernphp-out/ /
`

const downloadOptions = `  custom-url:
    - "watcher:https://github.com/e-dant/watcher/archive/refs/tags/0.14.5.tar.gz"
    - "brotli:https://github.com/google/brotli/archive/refs/tags/v1.2.1.tar.gz"
`

const probe = `<?php
$extensions = [];
foreach (get_loaded_extensions() as $extension) {
    $name = strtolower($extension);
    $extensions[$name === 'zend opcache' ? 'opcache' : $name] = phpversion($extension) ?: null;
}
ksort($extensions);
echo json_encode(['php' => PHP_VERSION, 'zts' => (bool) PHP_ZTS, 'extensions' => $extensions], JSON_THROW_ON_ERROR);
`

type Runtime struct {
	PHP        string             `json:"php"`
	ZTS        bool               `json:"zts"`
	Extensions map[string]*string `json:"extensions"`
}

type Manifest struct {
	Backend               string   `json:"backend,omitempty"`
	NativeArtifact        string   `json:"native_artifact_key,omitempty"`
	GoToolchain           string   `json:"go_toolchain"`
	Schema                int      `json:"schema"`
	Target                Target   `json:"target"`
	Builder               string   `json:"builder_image"`
	Verifier              string   `json:"runtime_image"`
	FrankenPHP            string   `json:"frankenphp_revision"`
	Requested             []string `json:"requested_extensions"`
	Runtime               Runtime  `json:"runtime"`
	AppDigest             string   `json:"application_sha256,omitempty"`
	DownloadOptionsDigest string   `json:"download_options_sha256,omitempty"`
	DockerfileDigest      string   `json:"dockerfile_sha256,omitempty"`
	SHA256                string   `json:"binary_sha256"`
	ELFLibraries          []string `json:"elf_libraries"`
	MachOLibraries        []string `json:"macho_libraries,omitempty"`
}

func Doctor(ctx context.Context, plan Plan, w io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if plan.Target.OS == "darwin" {
		config, _, err := darwinPHPConfig(ctx, plan, w)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "darwin/arm64: PHP %s ZTS via %s\n", plan.PHP, config)
		return nil
	}
	info := exec.CommandContext(ctx, "docker", "info", "--format", "{{.OSType}}/{{.Architecture}}")
	info.Stderr = w
	out, err := info.Output()
	if err != nil {
		return fmt.Errorf("Docker info: %w", err)
	}
	fmt.Fprint(w, string(out))
	if !strings.HasPrefix(string(out), "linux/") {
		return errors.New("P0 needs a Linux Docker engine")
	}
	buildx := exec.CommandContext(ctx, "docker", "buildx", "version")
	buildx.Stdout, buildx.Stderr = w, w
	if err := buildx.Run(); err != nil {
		return fmt.Errorf("Docker Buildx: %w", err)
	}
	return nil
}

type buildMode uint8

const (
	onlineBuild buildMode = iota
	offlineRestore
	offlineCompile
)

func Build(ctx context.Context, plan Plan, log io.Writer) error {
	return build(ctx, plan, onlineBuild, "", log)
}

func BuildOffline(ctx context.Context, config string, plan Plan, compile bool, log io.Writer) error {
	if err := CheckLock(config, plan); err != nil {
		return err
	}
	if compile {
		modules, err := checkPrepared(ctx, plan)
		if err != nil {
			return err
		}
		return build(ctx, plan, offlineCompile, modules, log)
	}
	if !plan.Cache {
		return fmt.Errorf("offline artifact retrieval requires build.cache enabled")
	}
	return build(ctx, plan, offlineRestore, "", log)
}

func build(ctx context.Context, plan Plan, mode buildMode, modules string, log io.Writer) error {
	contextDir, err := os.MkdirTemp("", "modernphp-context-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(contextDir)
	appDigest, err := stage(plan, filepath.Join(contextDir, "app"))
	if err != nil {
		return fmt.Errorf("stage application: %w", err)
	}
	if err := os.MkdirAll(plan.Output, 0755); err != nil {
		return err
	}
	bundle, err := os.MkdirTemp(plan.Output, ".build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(bundle)

	manifest := Manifest{
		Schema: 1, Backend: plan.Backend, Target: plan.Target, Builder: plan.Builder,
		Verifier: plan.Runtime, FrankenPHP: frankenRevision, Requested: plan.Extensions, AppDigest: appDigest,
	}
	if plan.Target.OS == "darwin" {
		err = buildDarwin(ctx, plan, contextDir, bundle, log)
	} else if plan.Backend == "native" {
		manifest.NativeArtifact, err = buildNative(ctx, plan, contextDir, appDigest, bundle, mode, modules, log)
	} else {
		err = buildUpstream(ctx, plan, contextDir, bundle, log, &manifest)
	}
	if err != nil {
		return err
	}

	binary := filepath.Join(bundle, "app")
	if plan.Target.OS == "darwin" {
		manifest.MachOLibraries, err = checkMachO(binary)
	} else {
		manifest.ELFLibraries, err = checkELF(binary)
	}
	if err != nil {
		return err
	}
	info, err := buildinfo.ReadFile(binary)
	if err != nil {
		return fmt.Errorf("read FrankenPHP Go build metadata: %w", err)
	}
	runtime, err := verify(ctx, plan, binary, mode != onlineBuild, log)
	if err != nil {
		return err
	}
	hash, err := digestFile(binary)
	if err != nil {
		return err
	}
	manifest.GoToolchain = info.GoVersion
	manifest.Runtime = runtime
	manifest.SHA256 = hash
	var metadata bytes.Buffer
	if err := WriteJSON(&metadata, manifest); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(bundle, "manifest.json"), metadata.Bytes(), 0644); err != nil {
		return err
	}
	if plan.Backend == "native" && plan.Target.OS == "linux" {
		var sbom bytes.Buffer
		if err := writeSBOM(&sbom, plan, manifest, info); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(bundle, "sbom.cdx.json"), sbom.Bytes(), 0644); err != nil {
			return err
		}
	}
	if err := os.Chmod(bundle, 0755); err != nil {
		return err
	}
	return publish(ctx, bundle, plan.Output)
}

func buildUpstream(ctx context.Context, plan Plan, dir, bundle string, log io.Writer, manifest *Manifest) error {
	embed := ""
	if plan.Embed {
		embed = "/modernphp-app/"
	}
	recipe := fmt.Sprintf(dockerfile, plan.Builder, plan.PHP, strings.Join(plan.Extensions, ","), embed)
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(recipe), 0600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "download-options.yaml"), []byte(downloadOptions), 0600); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "docker", "buildx", "build", "--platform", "linux/amd64", "--progress", "plain", "--output", csvOption("type=local", "dest="+bundle), dir)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("upstream build: %w", err)
	}
	manifest.DockerfileDigest = fmt.Sprintf("%x", sha256.Sum256([]byte(recipe)))
	manifest.DownloadOptionsDigest = fmt.Sprintf("%x", sha256.Sum256([]byte(downloadOptions)))
	return nil
}

func checkELF(path string) ([]string, error) {
	binary, err := elf.Open(path)
	if err != nil {
		return nil, err
	}
	defer binary.Close()
	if binary.Machine != elf.EM_X86_64 || binary.Class != elf.ELFCLASS64 || binary.OSABI != elf.ELFOSABI_NONE && binary.OSABI != elf.ELFOSABI_LINUX {
		return nil, errors.New("expected a Linux amd64 ELF binary")
	}
	libraries, err := binary.ImportedLibraries()
	slices.Sort(libraries)
	return libraries, err
}

func csvOption(fields ...string) string {
	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)
	_ = writer.Write(fields)
	writer.Flush()
	return strings.TrimSuffix(buf.String(), "\n")
}

func verify(ctx context.Context, plan Plan, binary string, offline bool, log io.Writer) (Runtime, error) {
	if plan.Target.OS == "darwin" {
		return probeLocalPHP(ctx, plan, binary, []string{"php-cli"}, log)
	}
	if offline {
		if err := native.CheckLocalImage(ctx, plan.Runtime); err != nil {
			return Runtime{}, fmt.Errorf("offline verification requires local image %s: %w", plan.Runtime, err)
		}
	} else {
		if err := native.PullImage(ctx, plan.Runtime, log); err != nil {
			return Runtime{}, fmt.Errorf("fetch verifier image: %w", err)
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	containerName := "modernphp-verify-" + filepath.Base(filepath.Dir(binary))
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = exec.CommandContext(cleanup, "docker", "rm", "-f", containerName).Run()
	}()
	mount := csvOption("type=bind", "source="+binary, "target=/modernphp", "readonly")
	cmd := exec.CommandContext(ctx, "docker", "run", "--pull=never", "--rm", "-i", "--name", containerName,
		"--platform", "linux/amd64", "--network", "none", "--cap-drop", "ALL",
		"--security-opt", "no-new-privileges", "--user", "65534:65534", "--mount", mount,
		plan.Runtime, "/bin/sh", "-ec", "cat >/tmp/probe.php; exec /modernphp php-cli /tmp/probe.php")
	cmd.Stdin, cmd.Stderr = strings.NewReader(probe), log
	result, err := cmd.Output()
	if err != nil {
		return Runtime{}, fmt.Errorf("runtime probe: %w", err)
	}
	return parseRuntime(plan, result)
}

func parseRuntime(plan Plan, result []byte) (Runtime, error) {
	var runtime Runtime
	if err := json.Unmarshal(result, &runtime); err != nil {
		return Runtime{}, fmt.Errorf("parse runtime probe: %w", err)
	}
	if runtime.PHP != plan.PHP || !runtime.ZTS {
		return Runtime{}, fmt.Errorf("expected PHP %s ZTS, got %s (ZTS=%t)", plan.PHP, runtime.PHP, runtime.ZTS)
	}
	for _, extension := range plan.Extensions {
		if _, loaded := runtime.Extensions[extension]; !loaded {
			return Runtime{}, fmt.Errorf("required extension %q is missing", extension)
		}
	}
	return runtime, nil
}
