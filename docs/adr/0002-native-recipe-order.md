# ADR 0002 · Native recipe order

The P0 reference is accepted. Its local timings and artifact are recorded in ADR 0001. P1 moves compilation into ModernPHP. Lockfiles and offline guarantees belong to P2.

## Implementation order

1. Establish a direct PHP 8.5.13 ZTS bootstrap and a static library recipe. PHP uses its released source archive, `configure`, GNU Make and the embed SAPI. zlib supplies the first independent native dependency. Both recipes pin the upstream SHA-256. The toolchain container supplies compilers and utilities. Recipe execution calls the configure and build tools directly.
2. Verify the FrankenPHP link contract against the pinned source with the bootstrap PHP. Generate the upstream `app.tar` and `app_checksum.txt`, and derive include and linker arguments from the installed PHP. Prove the embedding path before expanding the extension matrix.
3. Extend the graph from leaves to dependents. Build OpenSSL, Oniguruma, ICU and libsodium independently. Feed zlib and selected compression and TLS inputs into libcurl, libzip, libpq and libxml2 as required by the chosen build options. Configure libpq separately from the PostgreSQL server.
4. Build the required libphp profile, then link it into FrankenPHP. Validate all 14 requested modules from the final executable. Repeat with one PHP file edited, an unchanged app and a modified recipe input.

PHP 8.5.13 already includes OPcache in its build definitions. Its OPcache configuration exposes separate JIT controls. DOM additionally requires the PHP libxml and Lexbor modules. XML defaults to libxml2, PDO PGSQL requires both PDO and libpq, and mbregex adds Oniguruma to mbstring. Verify the complete final link graph in the actual configure output, including any flags required for static archives.

## Cache contract

The first implementation keys a complete output directory by recipe declaration, the target and pinned toolchain image, plus keys of its dependencies. A checksum covers the paths, executable modes and contents of restored files. Per-key locks serialize concurrent writers. Failed recipes publish no cache entry. The source cache keys archives by their separately verified upstream SHA-256.

The final-link node will add the staged application digest to its key. Upstream build scripts and StaticPHP recipes are references. No source or recipe code has been imported into these initial recipes.

## Verified initial graph

The zlib 1.4 recipe and the zlib → libzip 1.12.1 graph completed with the pinned linux/amd64 toolchain under emulation. CMake selected the installed zlib archive from its dependency prefix. Both nodes restored verified output on the repeat with no builder callback, in 16 ms and 11 ms respectively. The initial libzip recipe enables zlib and leaves optional compression and crypto providers disabled until they are represented as explicit inputs.

The PHP bootstrap also completed on the emulated amd64 toolchain. It built and installed PHP 8.5.13 ZTS, static `libphp.a`, the CLI, headers and `php-config`. Its CLI probe verified filter, session and tokenizer. The cold recipe took 17m48s. The verified repeat restored 115.76 MB of build outputs in 308 ms without calling the compiler. These are development measurements under emulation.

## Native Linux amd64 verification

[GitHub Actions run 46290402353](https://github.com/andreybolonin/modernphp/actions/runs/46290402353) passed at commit `920e4f7`. The independent backend built FrankenPHP with static PHP 8.5.13 ZTS and all 14 requested extensions. Clean Debian passed the embedded PHP CLI and HTTP smoke tests.

| Scenario | Wall time | Verified behavior |
|---|---:|---|
| Cold build | 748.33 s | Native PHP and FrankenPHP compiled |
| Unchanged build | 5.88 s | All nodes restored from cache |
| One PHP file edited | 120.38 s | Only FrankenPHP relinked. Updated PHP and static asset passed smoke tests |

These timings are for the native backend. A like-for-like comparison with upstream remains open.

## Sources

- [PHP 8.5.13 announcement and release hashes](https://news-web.php.net/php.announce/515)
- [PHP 8.5.13 configure definitions](https://github.com/php/php-src/tree/php-8.5.13/ext)
- [libzip 1.12.1 source release](https://libzip.org/download/)
- [zlib 1.4 release](https://github.com/madler/zlib/releases/tag/v1.4)
- [Pinned FrankenPHP embedding implementation](https://github.com/php/frankenphp/blob/30c6bb778ebbb56d7dceb939993160210fba01b2/embed.go)
