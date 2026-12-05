package native

import (
	"archive/tar"
	"context"
	"crypto/md5"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const linkRecipe = `FROM %s AS build
WORKDIR /go/src/app
COPY embed/ ./
COPY module-checksums /tmp/modernphp-module-checksums
COPY deps/ /opt/modernphp/deps/
COPY link.sh /tmp/modernphp-link.sh
RUN /bin/sh /tmp/modernphp-link.sh
FROM scratch
COPY --from=build /out/ /
`

const linkScript = `set -eu
test "$(git rev-parse HEAD)" = "%s"
sha256sum -c /tmp/modernphp-module-checksums
mkdir -p /out/licenses
cp LICENSE /out/licenses/FrankenPHP.txt
ln -s /opt/modernphp/deps/%s /opt/modernphp/php
export PATH="/opt/spc-pkgroot/go-xcaddy/bin:$PATH" GOTOOLCHAIN=local GOWORK=off CGO_ENABLED=1
export CGO_CFLAGS="$(/opt/modernphp/php/bin/php-config --includes) -DFRANKENPHP_VERSION=1.14.0"
cpp_archive="$(g++ -print-file-name=libstdc++.a)"
php_libs="$(/opt/modernphp/php/bin/php-config --libs | sed "s@-lstdc++\$@$cpp_archive@; s@-lstdc++ @$cpp_archive @g")"
export CGO_LDFLAGS="-L/opt/modernphp/php/lib -lphp $(/opt/modernphp/php/bin/php-config --ldflags) $php_libs -lpthread"
cd caddy
go build -mod=readonly -trimpath -buildmode=pie -tags=nobrotli,nowatcher,nomercure -ldflags="-linkmode=external -extldflags '-static-libgcc -Wl,--gc-sections'" -o /out/app ./frankenphp
go mod verify
(cd .. && sha256sum -c /tmp/modernphp-module-checksums)
go version -m /out/app >/out/licenses/build-info.txt
for dep in /opt/modernphp/deps/*; do if test -d "$dep/licenses"; then cp -r "$dep/licenses" "/out/licenses/$(basename "$dep")"; fi; done
`

func FrankenPHP(revision, appDigest, phpID string, libraries []string) Recipe {
	return Recipe{
		ID: "frankenphp", Version: revision, License: "MIT",
		SourceSHA256: appDigest, Dependencies: append([]string{phpID}, libraries...),
		Files: []InputFile{
			{"go.mod", "7c177a2ebb4e67622508774c6fe31a9c61f1750d221c673305eabfa6e01d32dd"},
			{"go.sum", "b31a29ae1684878fca2306bd61ed531e7ead74235acad931c3653ccfb0207f6c"},
			{"caddy/go.mod", "d4242937ec3f2afcc26f331f46398ca2df6886db07bb5c3eaccd269f261d24a5"},
			{"caddy/go.sum", "c86fe7566f9d2aaf164f1bb51bda27c768ce7f56f37c9004f1119cb4455d2094"},
		},
		Revision: 3, Outputs: []string{"app", "licenses/FrankenPHP.txt", "licenses/build-info.txt"},
		Commands: [][]string{{linkRecipe, linkScript}},
	}
}

func LinkBuilder(app, phpID string, cacheGo bool, log io.Writer) Builder {
	return func(ctx context.Context, node Node, deps map[string]string, output string) error {
		ctx, cancel := context.WithTimeout(ctx, time.Hour)
		defer cancel()
		dir, err := os.MkdirTemp("", "modernphp-link-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		for _, dep := range node.Recipe.Dependencies {
			if err := os.CopyFS(filepath.Join(dir, "deps", dep), os.DirFS(deps[dep])); err != nil {
				return err
			}
		}
		if err := writeEmbedding(filepath.Join(dir, "embed"), app); err != nil {
			return err
		}
		if err := writeModuleChecksums(dir, node); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "link.sh"), []byte(fmt.Sprintf(linkScript, node.Recipe.Version, phpID)), 0600); err != nil {
			return err
		}
		recipe := fmt.Sprintf(linkRecipe, node.Environment.Toolchain)
		if cacheGo {
			recipe = strings.Replace(recipe, "RUN /bin/sh", "RUN --mount=type=cache,target=/modernphp-go-build --mount=type=cache,target=/modernphp-go-mod env GOCACHE=/modernphp-go-build GOMODCACHE=/modernphp-go-mod /bin/sh", 1)
		}
		if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(recipe), 0600); err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, "docker", "buildx", "build", "--platform", "linux/amd64", "--progress", "plain", "--no-cache",
			"--output", "type=local,dest="+output, dir)
		cmd.Stdout, cmd.Stderr = log, log
		return cmd.Run()
	}
}

func writeModuleChecksums(dir string, node Node) error {
	var checksums strings.Builder
	for _, file := range node.Recipe.Files {
		fmt.Fprintf(&checksums, "%s  %s\n", file.SHA256, file.Path)
	}
	return os.WriteFile(filepath.Join(dir, "module-checksums"), []byte(checksums.String()), 0600)
}

func writeEmbedding(dst, app string) error {
	if err := os.Mkdir(dst, 0755); err != nil {
		return err
	}
	file, err := os.Create(filepath.Join(dst, "app.tar"))
	if err != nil {
		return err
	}
	defer file.Close()
	checksum := ""
	if app != "" {
		sum := md5.New() // The upstream filename suffix uses MD5. Cache identity uses SHA-256.
		w := tar.NewWriter(io.MultiWriter(file, sum))
		err := fs.WalkDir(os.DirFS(app), ".", func(path string, entry fs.DirEntry, err error) error {
			if err != nil || path == "." {
				return err
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if !info.IsDir() && !info.Mode().IsRegular() {
				return fmt.Errorf("unexpected staged entry %s", path)
			}
			header, err := tar.FileInfoHeader(info, "")
			if err != nil {
				return err
			}
			header.Name = path
			header.ModTime = time.Unix(0, 0)
			header.AccessTime, header.ChangeTime = time.Time{}, time.Time{}
			header.Uid, header.Gid, header.Uname, header.Gname = 0, 0, "", ""
			if err := w.WriteHeader(header); err != nil {
				return err
			}
			if info.IsDir() {
				return nil
			}
			input, err := os.Open(filepath.Join(app, filepath.FromSlash(path)))
			if err != nil {
				return err
			}
			defer input.Close()
			_, err = io.Copy(w, input)
			return err
		})
		closeErr := w.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		checksum = fmt.Sprintf("%x", sum.Sum(nil))
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dst, "app_checksum.txt"), []byte(checksum), 0644)
}
