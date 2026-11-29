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
COPY deps/ /opt/modernphp/deps/
RUN test "$(git rev-parse HEAD)" = "%s" && mkdir -p /out/licenses && cp LICENSE /out/licenses/FrankenPHP.txt
RUN set -eu; \
  ln -s /opt/modernphp/deps/%s /opt/modernphp/php; \
  export PATH="/opt/spc-pkgroot/go-xcaddy/bin:$PATH" GOTOOLCHAIN=local CGO_ENABLED=1; \
  export CGO_CFLAGS="$(/opt/modernphp/php/bin/php-config --includes) -DFRANKENPHP_VERSION=1.14.0"; \
  cpp_archive="$(g++ -print-file-name=libstdc++.a)"; \
  php_libs="$(/opt/modernphp/php/bin/php-config --libs | sed "s@-lstdc++\$@$cpp_archive@; s@-lstdc++ @$cpp_archive @g")"; \
  export CGO_LDFLAGS="/opt/modernphp/php/lib/libphp.a $(/opt/modernphp/php/bin/php-config --ldflags) $php_libs -lpthread"; \
  cd caddy; \
  go build -mod=readonly -trimpath -buildmode=pie -tags=nobrotli,nowatcher,nomercure -ldflags="-linkmode=external -extldflags=-static-libgcc" -o /out/app ./frankenphp; \
  go version -m /out/app >/out/licenses/build-info.txt; \
  for dep in /opt/modernphp/deps/*; do if test -d "$dep/licenses"; then cp -r "$dep/licenses" "/out/licenses/$(basename "$dep")"; fi; done
FROM scratch
COPY --from=build /out/ /
`

func FrankenPHP(revision, appDigest, phpID string, libraries []string) Recipe {
	return Recipe{
		ID: "frankenphp", Version: revision, License: "MIT",
		SourceSHA256: appDigest, Dependencies: append([]string{phpID}, libraries...),
		Revision: 2, Outputs: []string{"app", "licenses/FrankenPHP.txt", "licenses/build-info.txt"},
		Commands: [][]string{{linkRecipe}},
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
		recipe := fmt.Sprintf(linkRecipe, node.Environment.Toolchain, node.Recipe.Version, phpID)
		if cacheGo {
			recipe = strings.Replace(recipe, "RUN set -eu;", "RUN --mount=type=cache,target=/modernphp-go-build --mount=type=cache,target=/modernphp-go-mod set -eu; export GOCACHE=/modernphp-go-build GOMODCACHE=/modernphp-go-mod;", 1)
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
