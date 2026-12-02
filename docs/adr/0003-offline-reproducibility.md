# ADR 0003 · Verify repeatable offline builds

The [native Linux amd64 CI run](https://github.com/andreybolonin/modernphp/actions/runs/46964091928) passed locked online builds, offline artifact recovery, rejection of missing and corrupt artifacts, and an offline compilation with an empty result cache. Both execution paths verified the PHP fixture and its static asset on pinned Debian.

The release job runs two clean offline compilations of the same staged app and lockfile using the same prepared inputs. Between runs it clears the isolated compiled-artifact cache. Each recipe uses a new container. The job compares the manifest binary SHA-256 values after both executables pass smoke tests and records both hashes in the GitHub Actions summary.

A matching pair confirms binary equality for that runner and those inputs. The measurement does not establish equality across toolchain upgrades or builds run at different times. Native tools may embed timestamps or other metadata. The lockfile fixes inputs and recipe commands. The comparison reports reproducibility separately from functional acceptance.

The repeat-build comparison is pending in native CI. Local checks cover cache integrity, cancellation, concurrent publication and invalidation for the real extension recipe graph.
