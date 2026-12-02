# RFC-0001: ModernPHP — Native PHP Build System

**Status:** Draft / proposed for implementation  
**Audience:** Codex, maintainers, build engineers  
**Implementation language:** Go  
**Primary targets:** PHP CLI, PHP Micro and FrankenPHP build artifacts (FrankenPHP first)

## 1. Objective

Build a Go-native, framework-agnostic alternative to static-php-cli that compiles PHP, native libraries and selected extensions, and integrates with upstream FrankenPHP to produce executables with optional embedded PHP source and assets. Use pinned upstream tooling only for the P0 reference build; implement an independent Go build engine in P1. Do not fork FrankenPHP or rewrite PHP itself.

The tool's responsibility ends at producing and verifying build artifacts. Runtime management, application servers, deployment, process supervision, installed PHP version management, application configuration and framework-specific workflows are explicitly out of scope. Executing artifacts in isolated acceptance tests is permitted solely to verify build correctness.

## 2. Upstream baseline

- [StaticPHP](https://github.com/crazywhalecc/static-php-cli): static PHP builds, extension recipes, dependency management and CLI/micro targets. Default branch v3 is under development; distinguish v2 and v3 contracts and pin the compatible revision.
- [FrankenPHP embedding](https://frankenphp.dev/docs/embed/): existing upstream support for embedded PHP source/assets, `build-static.sh`, `EMBED`, `PHP_EXTENSIONS`, Docker builders and `php-cli` / `php-server` commands.
- [FrankenPHP source](https://github.com/php/frankenphp): inspect the exact pinned build scripts before implementing integration.

Existing embedding is not compilation of PHP to machine code or source protection. Do not invent an embedding format or assume a stable internal upstream API. Preserve upstream licenses and notices when importing recipes.

## 3. Scope and priorities

| Phase | Scope | Indicative effort |
|---|---|---|
| P0 / 0.1 | Go CLI, Docker upstream backend, generic PHP fixture, manifest, smoke tests | 1–2 weeks |
| P1 / 0.2 | Native Go executor, minimal DAG, independent PHP ZTS and FrankenPHP build, initial 14-extension profile, local dependency-level artifact cache | 3–6 weeks |
| P2 / 0.3 | Lockfile, offline cache retrieval, cache hardening and offline compilation | 3–6 weeks |
| P3 / 1.0 | Linux amd64 offline verification, configurable extension catalog, SBOM, signing, production hardening | 4–8 weeks |
| Later | macOS, Windows where upstream supports target, micro, remote cache, private registry | separately estimated |

Estimates are planning assumptions, not commitments. Full StaticPHP feature parity is not a release criterion. PHP 8.6 must be treated as experimental until the selected upstream release and extension matrix support it. Use a pinned supported stable version for mandatory CI.

## 4. Build CLI contract (proposed)

### P0 — required CLI

```sh
modernphp doctor
modernphp validate
modernphp plan --json
modernphp build
```

All commands accept `--config`. `plan` is side-effect-free and does not download or compile. P0 supports only FrankenPHP on linux/amd64 + glibc.

### P1 — native build

Retain the P0 CLI; add `build --backend=native` and support native planning via configuration. Native is the default backend for P1. Local artifact caching is enabled by default in P1; `build.cache: false` bypasses compiled-result cache reads and writes for benchmarking. The upstream backend is retained only for baseline comparison.

### P2 — locking and offline cache guarantees

```sh
modernphp lock
modernphp build --locked
modernphp build --offline --locked
```

`lock` explicitly resolves build dependencies. Locked builds reject changes to resolved PHP/FrankenPHP/StaticPHP revisions, extension selection, target, backend, recipes, patches, build flags, toolchain/image identity or dependency checksums. Verify input integrity; never silently update the lock. Application contents are excluded from the lockfile: their staged digest belongs in the manifest and final artifact cache key. Output paths and scheduling concurrency do not constitute lock drift unless they affect build semantics.

P2 offline mode guarantees retrieval and publication of a verified cached artifact without network access; a miss fails explicitly. P2 also adds offline compilation from preloaded inputs. P3 verifies that guarantee for Linux amd64 and the supported extension profiles. Later commands such as `inspect`, `extensions list` and `cache prune` are optional and must not be advertised before implementation.

No run, serve, deploy, install or runtime-management commands.

## 5. Configuration

```yaml
schema: 1
php:
  version: '8.5' # pin exact patch in P1; lockfile in P2
  zts: true
target:
  type: frankenphp
  os: linux
  arch: amd64
  libc: glibc
extensions:
  - opcache
  - pdo
  - pdo_pgsql
  - redis
  - intl
  - mbstring
  - curl
  - openssl
  - sodium
  - zip
  - dom
  - xml
  - sockets
  - pcntl
application:
  path: ./app # prepared input directory
  embed: true
build:
  backend: native # P1; use upstream for P0 only
  concurrency: 4
  cache: true
output:
  path: dist/app # bundle root; current/app is the published executable
```

This is the proposed ModernPHP schema, not StaticPHP's schema. Validate strictly, reject unknown keys, use safe defaults, resolve relative paths relative to config location. The extension list is a desired profile; validate each entry against the pinned upstream matrix, including platform and ZTS constraints. Start with a smaller known-working set. Do not infer framework or application requirements; extension selection is explicit. Never silently omit an extension.

## 6. Architecture

```text
CLI -> Config + Lock -> Planner / DAG -> Scheduler -> Build Backend
                            |                |          |
                       Registry         Artifact CAS   Upstream / Native
                                                         |
Prepared source -> Staging -> Embed -> FrankenPHP link -> Verification
                                                         |
                                             Binary + manifest + licenses
```

Repository layout:

```text
cmd/modernphp/main.go
internal/cli/
internal/config/
internal/lockfile/
internal/registry/
internal/resolve/
internal/plan/
internal/executor/
internal/cache/
internal/source/
internal/toolchain/
internal/backend/upstream/
internal/backend/native/
internal/target/frankenphp/
internal/application/
internal/manifest/
internal/verify/
recipes/
fixtures/php/
tests/integration/
docs/adr/
```

Use standard Go libraries by default; Cobra and a strict YAML parser are proposed optional dependencies. Avoid CGO in the CLI itself. CGO remains necessary for building FrankenPHP. Keep interfaces small, use context cancellation and typed errors, and avoid a framework-style DI container.

Proposed interfaces:

```go
type Backend interface {
    Plan(ctx context.Context, req BuildRequest) (Plan, error)
    Build(ctx context.Context, plan Plan) (Artifact, error)
}
type Executor interface {
    Run(ctx context.Context, spec CommandSpec) error
}
type Cache interface {
    Get(ctx context.Context, key Digest) (Artifact, bool, error)
    Put(ctx context.Context, key Digest, artifact Artifact) error
}
```

Types are illustrative; define immutable inputs and explicit artifact contracts. Avoid leaking upstream-specific flags into the domain model.

## 7. P0 — upstream integration

1. Inspect pinned StaticPHP and FrankenPHP versions, licenses, scripts and Docker image availability. Record compatibility in an ADR.
2. Implement config, validation, doctor, plan and build CLI.
3. Stage app in isolated directory; do not mutate original project.
4. Accept a prepared application directory, including any vendor dependencies supplied by the caller. Do not run Composer or framework-specific preparation automatically.
5. Use a pinned FrankenPHP Docker builder digest as the initial backend. Generate build context and invoke its documented build script with the appropriate embedding path and extension selection. Resolve actual output name/path from the pinned contract. Pass arguments as argv, not shell interpolation.
6. Stage binary, manifest and licenses together in a temporary directory on the destination filesystem. Verify the complete bundle before publication. Publish an immutable generation directory and atomically replace a `current` symlink pointing to it under a per-output lock. Readers resolve the generation once. On failure retain the previous generation; clean staging directories and containers. Never overwrite bundle members independently.
7. Produce a manifest with runtime versions, target, requested and actually loaded extensions (including versions where available), staged application digest, input digests and output SHA-256. Reject missing requested extensions. P0 verification target: linux/amd64 + glibc, clean `debian:bookworm-slim` image pinned by digest before implementation. Record the digest and any explicitly required runtime packages; no build tools in the verification image. If incompatible, revise the baseline via ADR before claiming acceptance.

Never promise a fully static glibc binary: GNU builds may retain system dependencies. Verify with ELF tooling and a clean runtime image. Distinguish GNU and musl compatibility. Do not assume that a binary built on one Linux distribution runs on every other distribution.

## 8. Native backend and recipes

### P1 — Native Go Build Engine and minimal DAG

After the P0 reference build, implement the native backend directly. Independence from StaticPHP is the fixed P1 objective, not an optional migration outcome. Do not expand the upstream wrapper beyond baseline needs.

The mandatory initial profile contains 14 requested extensions: `openssl`, `curl`, `mbstring`, `intl`, `pdo`, `pdo_pgsql`, `opcache`, `redis`, `zip`, `sodium`, `dom`, `xml`, `pcntl`, `sockets`. Resolve their actual transitive dependencies for the pinned PHP release, including any mandatory core modules. Verify extension availability and ZTS compatibility; do not silently drop unsupported entries. AMQP and other extensions are later additions.

Implement a minimal deterministic DAG and bounded executor in Go. Build native libraries, PHP ZTS with embed SAPI, and FrankenPHP using the resulting PHP artifacts and upstream Go/CGO integration. Invoke configure, Make, CMake and compilers directly as appropriate. Do not invoke StaticPHP, its PHP CLI, or an upstream wrapper that invokes StaticPHP transitively. Use its recipes only as a technical reference; preserve applicable licenses, copyright notices and attribution for reused material. Inspect the pinned license before copying code or recipes.

Start with PHP core and the verified dependency graph (e.g. libxml2, zlib, OpenSSL, curl, libpq, ICU, libzip, libsodium and Oniguruma as required). Pin source versions and checksums in recipes even before the P2 lockfile. P1 requires a complete native build on linux/amd64 + glibc; no full extension parity, remote cache or offline compilation guarantee is required yet. Local dependency-level artifact caching is mandatory in P1.

Each recipe declares name, version, source URL, SHA-256, license, dependency IDs, supported target tuples, patches, build system, configure/build/install argument lists and output artifacts. Support custom Go handlers for exceptional recipes; avoid embedding an unrestricted scripting language in the default schema. Recipes are executable trusted code; never load an untrusted remote registry automatically.

Native PHP build must produce the headers, libraries and metadata needed by the pinned FrankenPHP CGO build. Inspect upstream for exact ZTS, embed SAPI, linker and pkg-config requirements; do not fabricate flags. Validate static extension registration and symbols. Use upstream FrankenPHP embedding mechanism for final linking. Keep CLI, micro and FrankenPHP targets distinct.

## 9. Dependency resolver and executor

- Construct DAG with explicit dependency edges; detect cycles and version conflicts with readable diagnostics.
- Use deterministic topological ordering for plans and lockfiles.
- Execute independent nodes with bounded worker pool; coordinate nested `make -j` budgets to avoid CPU/RAM oversubscription.
- Use per-node isolated build directories and staged install prefixes; avoid concurrent writes to shared prefixes.
- Stream stdout/stderr to labeled logs, retain per-step log files, preserve exit codes.
- Propagate cancellation, terminate process groups on Linux, reap descendants, handle timeout and SIGINT.
- Fail dependent nodes on upstream failure, never publish partial artifacts.
- Only retry safe transient downloads, not arbitrary compilation errors.

## 10. Cache and reproducibility

### P1 — mandatory local artifact cache

Separate source cache, compiled library cache, PHP runtime cache, and app/link cache. Cache identity includes source digests, patches, recipe version, resolved dependency keys, target OS/arch/libc, compiler and linker versions, flags, build image digest and relevant environment. App key includes all staged source/assets, including any supplied vendor contents; secrets must not enter keys or manifests.

Use SHA-256 content addressing, atomic writes, per-key locks, integrity checks on reads and cache schema versioning. A modified PHP file must invalidate app/link artifacts, not unchanged native dependency artifacts (once native backend supports such granularity). Do not claim this behavior for P0 Docker backend unless measured.

P1 must implement cache reuse before expanding the native recipe registry. Cache complete staged outputs (including headers, libraries and metadata), not merely success markers. Restore outputs into isolated prefixes; never reuse incomplete or failed builds. A cache miss compiles only the affected node and its invalidated dependents. Record hit/miss reasons and elapsed time per node.

| Artifact | Invalidation inputs |
|---|---|
| OpenSSL, ICU and other independent libraries | Source, recipe, patches, flags, toolchain and target |
| libcurl and dependent libraries | Own inputs plus dependency artifact keys |
| libphp ZTS | PHP version, extensions, flags and native dependency keys |
| FrankenPHP build inputs | Pinned Go sources/modules, CGO flags and libphp key |
| Embedded application / final link | Staged application digest and runtime/link inputs |

Changing one PHP source file must not rerun native library or libphp compilation. Reuse Go build cache where compatible with the pinned upstream embedding mechanism; final linking may still be necessary. P1 does not require a lockfile or a network-disabled build guarantee.

### P2/P3 — locking, offline guarantees and reproducibility

Lock exact source revisions, versions and checksums, toolchain/image identity and dependency graph. Normalize ordering, timestamps and paths where supported; use SOURCE_DATE_EPOCH where applicable. Test repeated clean builds; report reproducibility limitations rather than claiming byte-identical binaries without evidence.

## 11. Optional source embedding

Accept a prepared source directory and explicit inclusion/exclusion rules. Stage files without modifying the original input. Reject symlinks escaping the source root, unsafe paths and known credential files; exclude VCS metadata and build outputs by default. Do not generate application configuration, install dependencies, select worker mode or manage writable runtime state. Use the pinned upstream embedding contract and verify embedded fixture files are present and usable. Embedding is not source confidentiality or compilation of PHP source to machine code.

## 12. Build security and artifact metadata

- Least privilege: no privileged containers or automatic host package installation by default.
- Verify downloaded files and pinned images; keep TLS verification enabled.
- Prevent archive traversal, unsafe symlinks and command injection; constrain extraction and cleanup to owned directories.
- Explicitly trust build scripts; restrict credentials and network access.
- Generate third-party license inventory; account for transitive dependencies and static linking obligations.
- P3: SBOM (SPDX or CycloneDX), vulnerability scan with documented coverage, artifact signing and provenance; signing keys external to builds.
- Publish binary hash, manifest and licenses.

## 13. Testing and acceptance

Unit tests: config schema, lock drift, DAG ordering/cycles, cache keys, archive safety, cancellation, command arguments, redaction. Integration tests: real upstream container build, fixture application, verified extension list, invalid extension failure, failed build cleanup, concurrent cache writes. Use native Linux amd64 runners for release acceptance.

P0 acceptance:

- [ ] Go CLI builds and runs without installed PHP (Docker backend may contain PHP).
- [ ] `doctor` reports missing dependencies without modifying host.
- [ ] `plan` returns valid JSON and does not execute builds.
- [ ] `build` produces a real executable from a pinned upstream builder and a generic PHP fixture.
- [ ] An isolated smoke test executes a minimal embedded PHP fixture on a clean compatible target environment.
- [ ] For FrankenPHP, an isolated HTTP smoke test verifies embedded PHP and static assets; no server management feature is required.
- [ ] PHP version, ZTS, required extension list validated.
- [ ] Secrets excluded; failure is nonzero; original source unchanged; output checksum recorded.
- [ ] README includes build instructions and known limitations.

### P1 acceptance — independent native build

- Native Go CLI plans and executes a minimal DAG with deterministic ordering, bounded parallelism, cancellation and failure propagation.
- Real linux/amd64 + glibc build of PHP ZTS and FrankenPHP succeeds with all 14 requested extensions; verify loaded modules and embedded fixture in the clean runtime image.
- Build from a clean environment without preinstalled PHP or StaticPHP; no direct or transitive StaticPHP invocation. PHP built during the pipeline may be used for build-time tasks if required.
- Pin and verify source inputs; document recipe provenance and licenses.
- Preserve P0 artifact publication and verification contracts; record native build timings against the P0 baseline. No speedup is assumed.
- Demonstrate a local cache hit on an unchanged build; no native compiler invocation on a verified full-result hit.
- Modify exactly one PHP fixture file and verify the new embedded content; logs must show reuse of unchanged libraries and libphp.
- Change a recipe input and verify invalidation of affected nodes and their dependents, not unrelated nodes.
- Reject corrupt or incomplete cache entries; test concurrent writers and failed builds.

### P2 acceptance — locked artifact retrieval

- Deterministic lock and plan; drift rejection according to §4.
- Verified cache hit publishes the complete bundle with networking disabled; cache miss fails with a clear diagnostic.
- Corrupt cache entries are rejected; application edits invalidate the final artifact key without changing the dependency lock.
- Concurrent publication and injected failures preserve a consistent previous generation.

### P2 acceptance — cache hardening and offline compilation

- Preload all source archives, patches, toolchain images and Go/module inputs. Disable networking and start with an empty compiled-result cache; compile and verify a real artifact.
- Preserve P1 independence and demonstrate granular cache reuse with measurable evidence and the same fixture as P0.
- Verify cancellation and dependency-level cache invalidation for migrated recipes.

### P3 acceptance — Linux amd64 and extension selection

- Repeat P2 offline compilation and clean-runtime verification on Linux amd64 with glibc. This is the only release target.
- Accept an explicit YAML `extensions` list selected from the supported catalog. Resolve required modules and native libraries, and reject unknown selections with a diagnostic. Check the default profile, a custom profile, and added modules in native CI. Verify that changing the selection invalidates PHP and its dependents while allowing reuse of unchanged libraries.
- Publish SBOM, licenses, signatures and provenance; document compatibility and reproducibility limitations.

### P0 exit gate and P1 implementation

Measure three scenarios against pinned upstream with identical hardware, toolchain, extensions and application: cold build (empty result cache), unchanged repeat build, and rebuild after modifying exactly one PHP file. Record wall time, CPU time, peak RSS, cache hits, binary size and cache state. Report download time separately. Do not promise speedup solely from Go.

Record the P0 baseline and an ADR for the native recipe order. P1 independence from StaticPHP is already selected. Use measurements to prioritize recipe migration and P1 cache granularity; do not require a separate choice of migration objective. Offline compilation remains mandatory in P2.

### Build iteration policy and performance targets

The current P0 build has reportedly exceeded 30 minutes under amd64 emulation. This is an observation, not a completed benchmark. If compilation is progressing, allow the current reference build to finish. Preserve logs and intermediate artifacts (especially libphp) where the pinned backend permits safe reuse. Do not invest in optimizing the upstream wrapper. Record failures honestly; do not mark P0 accepted without a verified artifact.

Use a native Linux amd64 runner for the release profile. Record host/target architecture, emulation, CPU/RAM limits, compiler jobs and cache state; compare like-for-like native builds, not emulated P0 against native P1.

Indicative performance goals on a documented native runner (not release guarantees):

| Scenario | Target |
|---|---|
| Cold build | 5–15 minutes |
| Verified full cache hit | 1–10 seconds |
| One PHP source edit | 10–60 seconds |
| Add an extension | 2–5 minutes |
| Change PHP version | 3–10 minutes |

Extension and PHP-version changes may require full libphp recompilation. Report actual timings and bottlenecks; do not sacrifice correctness to meet these targets. P1 acceptance is based on verified cache behavior and correct artifacts, not absolute timing thresholds.

## 14. Instructions for Codex

1. Read repository AGENTS.md and existing code; preserve existing conventions if present.
2. Inspect upstream scripts at pinned commits and write `docs/adr/0001-upstream-backend.md` including verified command contracts, output paths, version constraints and licenses.
3. Complete and record P0 baseline results, then implement P1 native backend with local artifact caching as the next milestone. Implement the cache alongside the first native recipes, before expanding to all 14 extensions. Do not extend the upstream wrapper or generate empty implementations advertised as working.
4. Write tests alongside features, run `go fmt`, `go vet`, `go test ./...` and relevant integration tests. Record exact commands/results and distinguish skipped tests.
5. Run the actual generic PHP-to-binary build pipeline if Docker/network/toolchain are available. If blocked, report the blocker and reproducible commands; mocks do not establish successful linking.
6. Deliver source, sample configuration, fixture, CI workflow, README and acceptance checklist. Avoid modifying upstream repositories or unrelated project files.
7. Proceed to P1 after recording the P0 baseline and native recipe ADR. Stop after P1 acceptance for review before P2. Prefer small reviewable commits.

## 15. Decisions pending validation

- Working name ModernPHP; verify naming availability and choose project license before publishing.
- Pin compatible PHP, FrankenPHP, StaticPHP and Go versions after checking release support; PHP 8.6 optional initially.
- Linux amd64 with glibc is the sole release target.
- Verify the specified 14-extension P1 profile and its transitive dependencies.
- Confirm upstream embedding contract and static-linking license obligations with real build tests.

This RFC specifies proposed implementation, not a tested build. This RFC does not certify build or benchmark results; record actual results in the repository.
