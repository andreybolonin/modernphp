# ModernPHP

**ModernPHP is a native PHP build system written in Go.**

Build standalone PHP applications with FrankenPHP, parallel dependency compilation, and granular content-addressable artifact caching. No StaticPHP required.

The v0.2.0-alpha profile targets Linux amd64 with glibc and ships with PHP 8.5.13 ZTS and 14 extensions. ModernPHP can embed a prepared application directory and its supplied dependencies. The build needs network access to fetch pinned sources and Go modules. The resulting executable runs without a separate PHP installation on a compatible Linux system.

## Quick start

Use Go 1.25 or newer, a local Docker engine and Docker Buildx. Use a Linux amd64 Docker runner for native release validation.

```sh
CGO_ENABLED=0 go build -o modernphp ./cmd/modernphp
./modernphp doctor
./modernphp validate
./modernphp plan --json
./modernphp build
tests/integration/smoke.sh
```

The smoke script also needs Python 3.11 or newer. Each command accepts `--config path/to/modernphp.yaml`. Paths in the YAML file are relative to its directory. The default configuration uses the native backend and the 14-extension P1 profile. `modernphp.upstream.yaml` retains the P0 reference configuration and its `filter`, `session` and `tokenizer` profile. To exercise the native bootstrap with that profile, pass `--backend=native --config modernphp.upstream.yaml`. Set `application.embed: false` for an executable without an embedded application.

Use `application.exclude` for path patterns you want to omit. Patterns follow Go's `filepath.Match` syntax and match paths relative to the source root. ModernPHP skips source-control metadata and rejects symlinks and common credential filenames. Prepare inputs before invoking the build and omit credential material from the application.

ModernPHP 1.0 supports FrankenPHP's built-in `php-server`, including automatic HTTPS with `--domain`. The built-in configuration obtains certificates as an ACME client. Caddy's `acme_server` handler issues certificates to other clients and is outside the 1.0 support scope. Leave it disabled in custom Caddy configurations.

## Choose a PHP version

Set an exact version in your YAML config for a native FrankenPHP build.

```yaml
php:
  version: '8.6.0'
  zts: true
extensions: [bcmath, ctype, filter, opcache, session, tokenizer]
```

- **8.5.13** is the default and supports the full extension catalog below. The existing `8.5` alias resolves to this exact version.
- **8.6.0** is experimental. Its initial profile permits `bcmath`, `ctype`, `filter`, `opcache`, `session`, and `tokenizer`. Omit `extensions` to select this profile, or specify a subset. Its native CI job checks a locked build and the embedded fixture on Linux amd64.

An unsupported version or extension combination fails during planning. Refresh the lockfile after switching versions. The upstream reference backend uses 8.5.13.

## Choose PHP extensions

Set `extensions` in your YAML config to choose the native build profile.

```yaml
extensions: [pdo_pgsql, redis, bcmath, zip]
```

On PHP 8.5.13, omit the field for the default 14-extension profile or set `extensions: []` for the core PHP build. ModernPHP enables required dependencies such as PDO for `pdo_pgsql` and libxml for `dom` and `xml`. PHP core modules, including OPcache in PHP 8.5, may still be present. The manifest lists the requested and loaded extensions.

The catalog accepts `amqp`, `apcu`, `bcmath`, `calendar`, `ctype`, `curl`, `deepclone`, `dom`, `exif`, `fileinfo`, `filter`, `ftp`, `gd`, `grpc`, `iconv`, `imagick`, `intl`, `mbstring`, `memcached`, `mongodb`, `mysqli`, `opcache`, `openssl`, `pcntl`, `pdo`, `pdo_mysql`, `pdo_pgsql`, `pdo_sqlite`, `posix`, `protobuf`, `redis`, `session`, `shmop`, `simplexml`, `soap`, `sockets`, `sodium`, `sqlite3`, `sysvmsg`, `sysvsem`, `sysvshm`, `tokenizer`, `xml`, `xmlreader`, `xmlwriter`, `yaml`, and `zip`. Unknown names fail during planning. Refresh the lockfile after changing the list.

Select `session` alongside `redis` or `memcached` to enable the corresponding PHP session handler. The Memcached profile uses bundled FastLZ and zlib compression. The MongoDB profile uses OpenSSL TLS and zlib compression. MongoDB client-side field-level encryption and Memcached SASL are outside these profiles.

Select `sqlite3`, `pdo_sqlite`, or both. `pdo_sqlite` enables PDO, and `xmlreader` enables DOM. SQLite is built with runtime loading of external SQLite extensions disabled.

For MySQL, select `mysqli`, `pdo_mysql`, or both. These use the bundled mysqlnd driver with TLS support. For image processing, `gd` uses bundled libgd with PNG and JPEG support. `imagick` uses a static ImageMagick build with PNG and JPEG delegates. These additions target PHP 8.5.13 and are pending a native CI run.


## Lock native build inputs

```sh
./modernphp lock
./modernphp build --locked
```

The `lock` command writes `modernphp.lock` next to the selected configuration. It records the resolved native recipe graph, source and module checksums, PHP and extension profile, and compiler and verification image digests. The current registry already supplies exact pins, so creating the lockfile needs neither Docker nor a registry lookup. Commit the lockfile with the configuration.

A locked build rejects drift before compilation and leaves the lockfile intact. Edit application files and change the output path or cache setting without refreshing the lock. Run `modernphp lock` explicitly when changing the build profile or upgrading the recipe registry. Locked builds can fetch missing pinned inputs online.

### Restore an artifact offline

```sh
./modernphp build --offline --locked
```

With caching enabled, run a locked build online first. Offline mode restores the verified final artifact for the same staged app and runs its verification using the pinned Debian image already present in local Docker. It skips source fetches, dependency builds, linking, and image pulls. An absent or corrupt entry leaves the previously published bundle in place.

### Compile offline from prepared inputs

```sh
./modernphp lock
./modernphp prepare --locked
./modernphp build --offline --locked --compile
```

Run `prepare` with network access. It fetches the pinned compiler and Debian images into local Docker, caches verified source archives, and prepares a local Go module proxy from the pinned FrankenPHP module files. Source patches and recipe commands are embedded in ModernPHP and covered by the lock. Keep the same Docker daemon and `MODERNPHP_CACHE_DIR` for the offline build.

The offline compilation command checks the complete input set before starting a compiler. It runs each recipe and FrankenPHP linking with Docker networking disabled and image pulling blocked. It can reuse cached outputs. Set `build.cache: false` to bypass the compiled-result cache. If a lockfile was produced by an older recipe registry, refresh it with `modernphp lock` before preparing inputs.

## Output

The default bundle is `dist/app/current`. It contains `app`, `manifest.json` and `licenses/`. Tools reading several members should resolve `current` once and use that generation for all reads. On build failure the previous published generation stays available. Old generations are retained.

Native builds also publish `sbom.cdx.json` in CycloneDX 1.6 format. The SBOM records the executable SHA-256, native recipe sources and licenses, loaded PHP modules, and Go modules from the executable's build metadata. Its inventory covers ModernPHP's native recipes and runtime probe. The system libraries listed in the manifest, toolchain-supplied native libraries, and embedded application dependencies need separate inventory and scanning.

Linux amd64 CI scans the expanded PHP 8.5.13 profile with Grype and uploads `grype.json` alongside the exact SBOM and build manifest. Go matches use package URLs. Grype can infer missing CPE identifiers for native libraries, so review those matches and check coverage before a release. Findings are reported for triage. Scanner errors fail the CI step. To scan another native bundle with the same matching options, run `grype sbom:dist/app/current/sbom.cdx.json --add-cpes-if-none -o json`.

The executable targets Linux amd64/glibc. Consult the manifest's ELF dependency list and verify the actual runtime image before distribution. The [upstream ADR](docs/adr/0001-upstream-backend.md) describes online inputs and license coverage.

### Verify a GitHub release

A release tag such as `v1.0.0-rc.1` runs the Linux amd64 release workflow. The build prepares pinned inputs, compiles the PHP 8.5.13 profile offline, and runs CLI and HTTP smoke tests. A separate job signs the archive digest in a Sigstore SLSA provenance bundle, verifies the attestation against the tag and commit, and creates a GitHub release draft for review.

Download `modernphp-linux-amd64.tar.gz`, `SHA256SUMS`, and `provenance.sigstore.json` from the same release. Set `tag` to the release tag you downloaded, then verify the archive before extraction.

```sh
tag=v1.0.0-rc.1
repo=andreybolonin/modernphp
sha256sum --check SHA256SUMS
gh attestation verify modernphp-linux-amd64.tar.gz \
  --bundle provenance.sigstore.json --repo "$repo" \
  --signer-workflow "$repo/.github/workflows/release.yml" \
  --source-ref "refs/tags/$tag"
tar -xzf modernphp-linux-amd64.tar.gz
cd modernphp-linux-amd64
sha256sum --check SHA256SUMS
./modernphp --help
```

The archive includes the ModernPHP CLI, its license, and the locked example configuration and source. The `example/` directory contains the verified FrankenPHP executable, its manifest, SBOM, and license files.

The `Accept ModernPHP release` workflow takes a release tag, verifies the downloaded archive, and scans its exact `example/sbom.cdx.json` with Grype. The resulting CI artifact contains the report, SBOM, build manifest, and release archive checksum.

## Roadmap

- **P0** Accepted on the local reference build. Native Linux amd64 benchmark comparisons remain part of P1 validation.
- **P1** Build PHP ZTS and FrankenPHP through independent native recipes. Add dependency-level artifact caching and verify the 14-extension profile.
- **P2** Lock and verify resolved build inputs, add offline cache retrieval and enable offline compilation.
- **P3** Verify Linux amd64 and the configurable extension catalog. Publish SBOM, signatures and provenance.

## Verification

- [x] CLI compiles without CGO. Strict configuration, deterministic planning and secret-file rejection pass unit tests.
- [x] Publication tests cover concurrent writers and a failure after staging a generation.
- [x] The fixture passed a local amd64-emulated build and clean Debian CLI and HTTP smoke tests.
- [x] P1 native Linux amd64 verified all 14 extensions, the embedded PHP and static asset, and cache reuse.
- [ ] Cold, unchanged and one-PHP-file-change benchmarks compare the CLI with direct upstream on the same native runner.

## Development and release checks

The native recipe and cache tests are available in `internal/native`. Run the real compiler tests on a host with Docker Buildx and network access to the pinned source archives.

```sh
MODERNPHP_NATIVE_INTEGRATION=1 go test -v -timeout 70m ./internal/native
```

Native builds use the pinned compiler image for toolchain isolation. Go runs each recipe and links the pinned FrankenPHP sources directly. Use `plan --json` to see recipe dependencies and `build.cache: false` to bypass the compiled-result cache. `MODERNPHP_CACHE_DIR` overrides the default user cache directory.

Run the release acceptance script on Linux x86_64 with a Linux x86_64 Docker daemon.

```sh
tests/integration/native-amd64.sh ./modernphp
```

The script builds the 14-extension profile, checks PHP and static HTTP content in clean Debian, verifies a warm cache hit, changes one PHP file to verify that only final linking runs again, and tests offline restoration and compilation with an empty result cache. See the [native recipe ADR](docs/adr/0002-native-recipe-order.md) for the build and verification status.

The release job records the SHA-256 values from two clean offline compilations. See the [reproducibility ADR](docs/adr/0003-offline-reproducibility.md) for the comparison criteria.

## License

ModernPHP is licensed under the [MIT License](LICENSE). Bundled third-party components retain their own licenses.
