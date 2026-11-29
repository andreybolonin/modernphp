# ADR 0001 · Upstream backend for P0

Status: selected for P0, pending native Linux amd64 acceptance.

## Build contract

| Input | Selection |
|---|---|
| FrankenPHP | Commit `30c6bb778ebbb56d7dceb939993160210fba01b2`, release 1.14.0 source checked inside the builder |
| GNU builder, linux/amd64 | `docker.io/dunglas/frankenphp@sha256:38a1294ebf2f759573810eb0b347f680041a8bf69ff7bf2a504a1368083d5790` |
| Runtime verifier, linux/amd64 | Debian Bookworm Slim (2026-11-04), `docker.io/library/debian@sha256:c67e92c8099ba22853ab4cfda7cfb494d253d6012ca82dee98ba8976772af018` |
| PHP | 8.5.13 ZTS, with the P0 profile `filter,session,tokenizer` |
| ModernPHP Go toolchain | CI uses Go 1.27.4, with a minimum of Go 1.25 for the CLI |
| StaticPHP | The image script downloads a v3 nightly. Local probes reported `v3.0.0-alpha1`. The digest does not cover this download. |

The upstream work directory is `/go/src/app`. ModernPHP stages the application at `/modernphp-app`, calls `build-static.sh` with `LIBC=gnu`, sets `EMBED` and the explicit `PHP_EXTENSIONS` and exports `dist/frankenphp-linux-x86_64` via BuildKit's local exporter. The image uses AlmaLinux 8.10 and glibc 2.28. This digest replaces the newer 2026-11-23 image after its locally exported shell and glibc files were empty. The selected image executed successfully under amd64 emulation and reported glibc 2.36. The runtime probe runs with networking disabled and checks the exact PHP release, ZTS and all requested extensions on clean Debian.

The script rewrites `craft.yml` and delegates to StaticPHP v3. P0 selects `watcher` as the explicit library set, and the wrapper adds Brotli. StaticPHP's `download-options.custom-url` selects watcher 0.14.5 and Brotli 1.2.1 directly. This avoids the GitHub release discovery calls that returned HTTP 403 with `x-ratelimit-remaining: 0` on two local runs. PHP, Go tools and modules can still need online fetches. P1 must record and verify the exact StaticPHP executable, toolchain, source archives and transitive module inputs before offering locked builds.

The license bundle captures the FrankenPHP MIT text, license files found in the extracted sources and FrankenPHP build information. Go module license coverage and redistribution obligations require a dedicated inventory review before publishing binaries.

## Evidence and exit gate

The fixture passed locally on the selected Debian image. The runtime reported PHP 8.5.13 ZTS with filter, session and tokenizer loaded. The embedded CLI script and the loopback HTTP requests for PHP and a static asset all passed. The artifact was 80,648,776 bytes with SHA-256 `0276845393f9c57b939e5867ec8b7f9e5d9ef91fbf294a41ada63cd4ff146924`. FrankenPHP's Go build metadata reported Go 1.27.4.

The emulated cold upstream compilation step took 1,602.9 seconds, of which StaticPHP reported 49 seconds downloading its five inputs. The subsequent CLI invocation took 3.29 seconds with the compilation layer cached, including bundle verification and publication. These observations describe a single local run.

The workstation's Docker engine is Linux arm64. Local `--platform=linux/amd64` runs are emulated. The CI job runs on native Linux amd64 and must verify the embedded PHP response and static asset over loopback, in addition to the runtime and manifest checks.

Record cold, unchanged and one-PHP-file-change timings for direct upstream and ModernPHP on the same native runner. Use separate fresh BuildKit builders for cold measurements and keep the same builder within each series. Record download time from plain BuildKit/StaticPHP logs, output size and cached steps. Measure CPU time and peak RSS for the build worker or its cgroup, separately from client overhead. Keep performance claims pending until these measurements exist.
