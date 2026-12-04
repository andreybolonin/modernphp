#!/bin/sh
set -eu

if [ "$(uname -s)/$(uname -m)" != Linux/x86_64 ] ||
   [ "$(docker info --format '{{.OSType}}/{{.Architecture}}')" != linux/x86_64 ]; then
  echo "Native release acceptance requires a Linux x86_64 host and Docker daemon" >&2
  exit 1
fi

cli=$(cd "$(dirname "$1")" && pwd -P)/$(basename "$1")
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT

version=${2:-8.5.13}
mode=${3:-full}
case "$version:$mode" in
  8.5.13:full|8.5.13:catalog|8.6.0:full) ;;
  *)
    echo "unsupported acceptance version and mode: $version $mode" >&2
    exit 1
    ;;
esac

select_full_catalog() {
  sed -i '/^extensions:/s/]$/, sqlite3, pdo_sqlite, simplexml, xmlreader, xmlwriter, soap, apcu, memcached, mongodb, amqp, grpc, protobuf, yaml]/' "$root/modernphp.yaml"
}

cp modernphp.yaml "$root/modernphp.yaml"
case "$version" in
  8.5.13)
    # Exercise a manually selected profile that includes both the default and additional modules.
    sed -i '/^extensions:/s/]$/, filter, session, tokenizer, bcmath, calendar, ctype, exif, fileinfo, ftp, iconv, posix, shmop, sysvmsg, sysvsem, sysvshm, mysqli, pdo_mysql, gd, imagick, deepclone]/' "$root/modernphp.yaml"
    if [ "$mode" = catalog ]; then
      select_full_catalog
    else
      cp "$root/modernphp.yaml" "$root/expanded.yaml"
    fi
    ;;
  8.6.0)
    sed -i "/^  version:/c\  version: '$version'" "$root/modernphp.yaml"
    sed -i '/^extensions:/c\extensions: [bcmath, ctype, filter, opcache, session, tokenizer]' "$root/modernphp.yaml"
    ;;
esac
mkdir -p "$root/fixtures"
cp -R fixtures/php "$root/fixtures/php"
export MODERNPHP_CACHE_DIR="$root/cache"
link_ci_cache() {
  mkdir -p "$MODERNPHP_CACHE_DIR" "$1"
  cache_path=$(cd "$1" && pwd -P)
  ln -s "$cache_path" "$MODERNPHP_CACHE_DIR/$2"
}
if [ "$mode" = catalog ]; then
  if [ -n "${MODERNPHP_CI_SOURCES:-}" ]; then
    link_ci_cache "$MODERNPHP_CI_SOURCES" sources
  fi
  if [ -n "${MODERNPHP_CI_ARTIFACTS:-}" ]; then
    link_ci_cache "$MODERNPHP_CI_ARTIFACTS" artifacts
  fi
fi

"$cli" lock --config "$root/modernphp.yaml"
cp "$root/modernphp.lock" "$root/original.lock"
"$cli" lock --config "$root/modernphp.yaml"
cmp "$root/modernphp.lock" "$root/original.lock"

build() {
  log="$root/$1.log"
  if ! /usr/bin/time -p "$cli" build --locked --backend=native --config "$root/modernphp.yaml" >"$log" 2>&1; then
    cat "$log"
    exit 1
  fi
  grep -E '^\[|^(real|user|sys) ' "$log"
}

offline() {
  sudo unshare --net -- runuser -u "$(id -un)" -- env PATH="$PATH" MODERNPHP_CACHE_DIR="$root/cache" \
    "$cli" build --offline --locked --config "$root/modernphp.yaml" "$@"
}

if [ "$version" = "8.6.0" ]; then
  "$cli" prepare --locked --config "$root/modernphp.yaml"
  offline --compile >"$root/offline-compile.log" 2>&1 || { cat "$root/offline-compile.log"; exit 1; }
  grep -E '^\[' "$root/offline-compile.log"
  grep -q '^\[php-profile\] cache miss' "$root/offline-compile.log"
  grep -q '^\[frankenphp\] cache miss' "$root/offline-compile.log"
  cmp "$root/modernphp.lock" "$root/original.lock"
else
  build cold
fi
tests/integration/smoke.sh "$root/dist/app"
python3 - "$root/dist/app/current/manifest.json" "$version" <<'PYVERIFY'
import json
import sys
with open(sys.argv[1]) as manifest:
    runtime = json.load(manifest)["runtime"]
assert runtime["php"] == sys.argv[2], runtime
assert runtime["zts"], runtime
PYVERIFY
if [ "$mode" = catalog ]; then
  exit 0
fi
if [ "$version" = "8.6.0" ]; then
  if [ -n "${MODERNPHP_ACCEPTANCE_ARCHIVE:-}" ]; then
    bundle="$root/dist/app"
    tar -C "$bundle" -czf "$MODERNPHP_ACCEPTANCE_ARCHIVE" current "$(readlink "$bundle/current")"
  fi
  exit 0
fi
build warm
grep -q '^\[frankenphp\] cache hit' "$root/warm.log"
if grep -q 'cache miss' "$root/warm.log"; then
  echo "unexpected warm cache miss" >&2
  exit 1
fi


offline >"$root/offline.log" 2>&1 || { cat "$root/offline.log"; exit 1; }
grep -q '^\[frankenphp\] offline cache hit' "$root/offline.log"
tests/integration/smoke.sh "$root/dist/app"
previous=$(readlink "$root/dist/app/current")
printf '%s\n' '<?php echo "modernphp-updated";' >"$root/fixtures/php/public/index.php"
if offline >"$root/offline-miss.log" 2>&1; then
  echo "unexpected offline cache hit after changing the app" >&2
  exit 1
fi
grep -q 'offline cache miss' "$root/offline-miss.log" || { cat "$root/offline-miss.log"; exit 1; }
test "$(readlink "$root/dist/app/current")" = "$previous"
build edited
grep -q '^\[frankenphp\] cache miss' "$root/edited.log"
grep -q '^\[php-profile\] cache hit' "$root/edited.log"
test "$(grep -c 'cache miss' "$root/edited.log")" = 1
MODERNPHP_EXPECTED_PHP=modernphp-updated tests/integration/smoke.sh "$root/dist/app"
cmp "$root/modernphp.lock" "$root/original.lock"

previous=$(readlink "$root/dist/app/current")
key=$(python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))["native_artifact_key"])' "$root/dist/app/current/manifest.json")
printf 'corrupt\n' >"$root/cache/artifacts/v1/frankenphp/$key/sha256"
if offline >"$root/offline-corrupt.log" 2>&1; then
  echo "unexpected offline restore of a corrupt artifact" >&2
  exit 1
fi
grep -q 'artifact digest mismatch' "$root/offline-corrupt.log" || { cat "$root/offline-corrupt.log"; exit 1; }
test "$(readlink "$root/dist/app/current")" = "$previous"

"$cli" prepare --locked --config "$root/modernphp.yaml"
mv "$root/cache/artifacts" "$root/online-artifacts"
offline --compile >"$root/offline-compile.log" 2>&1 || { cat "$root/offline-compile.log"; exit 1; }
grep -q '^\[php-profile\] cache miss' "$root/offline-compile.log"
grep -q '^\[frankenphp\] cache miss' "$root/offline-compile.log"
cmp "$root/modernphp.lock" "$root/original.lock"
MODERNPHP_EXPECTED_PHP=modernphp-updated tests/integration/smoke.sh "$root/dist/app"

artifact_sha256() {
  python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))["binary_sha256"])' "$root/dist/app/current/manifest.json"
}
first_sha=$(artifact_sha256)
# This isolated test cache must contain no compiled results for the second build.
rm -rf "$root/cache/artifacts"
offline --compile >"$root/offline-repeat.log" 2>&1 || { cat "$root/offline-repeat.log"; exit 1; }
grep -q '^\[php-profile\] cache miss' "$root/offline-repeat.log"
grep -q '^\[frankenphp\] cache miss' "$root/offline-repeat.log"
cmp "$root/modernphp.lock" "$root/original.lock"
MODERNPHP_EXPECTED_PHP=modernphp-updated tests/integration/smoke.sh "$root/dist/app"
second_sha=$(artifact_sha256)

report_reproducibility() {
  printf 'First clean offline build SHA-256: %s\nSecond clean offline build SHA-256: %s\n' "$first_sha" "$second_sha"
  if [ "$first_sha" = "$second_sha" ]; then
    printf '%s\n' 'Both clean builds produced identical binaries on this runner.'
  else
    printf '%s\n' 'Both builds passed smoke tests and produced different binary hashes.'
  fi
}
report_reproducibility
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  report_reproducibility >>"$GITHUB_STEP_SUMMARY"
fi

# Switch from the expanded profile to the implicit default with the same app
# and compiled-result cache. The existing lock must reject the change.
sed -i '/^extensions:/d' "$root/modernphp.yaml"
previous=$(readlink "$root/dist/app/current")
if "$cli" build --locked --backend=native --config "$root/modernphp.yaml" >"$root/extension-lock.log" 2>&1; then
  echo "locked build accepted a changed extension profile" >&2
  exit 1
fi
grep -q 'lockfile.*drift' "$root/extension-lock.log" || { cat "$root/extension-lock.log"; exit 1; }
test "$(readlink "$root/dist/app/current")" = "$previous"

"$cli" lock --config "$root/modernphp.yaml"
build default-profile
grep -q '^\[php-profile\] cache miss' "$root/default-profile.log"
grep -q '^\[frankenphp\] cache miss' "$root/default-profile.log"
grep -q '^\[libpq\] cache hit' "$root/default-profile.log"
grep -q '^\[redis-source\] cache hit' "$root/default-profile.log"
if [ "$(grep -c 'cache miss' "$root/default-profile.log")" -ne 2 ]; then
  echo "changing extensions rebuilt an unchanged dependency" >&2
  exit 1
fi
MODERNPHP_EXPECTED_PHP=modernphp-updated tests/integration/smoke.sh "$root/dist/app"
python3 - "$root/dist/app/current/manifest.json" <<'PYDEFAULT'
import json
import sys

with open(sys.argv[1]) as manifest_file:
    manifest = json.load(manifest_file)
expected = {
    "curl", "dom", "intl", "mbstring", "opcache", "openssl", "pcntl",
    "pdo", "pdo_pgsql", "redis", "sockets", "sodium", "xml", "zip",
}
assert set(manifest["requested_extensions"]) == expected, manifest
loaded = manifest["runtime"]["extensions"].keys()
assert expected <= loaded, loaded
assert not loaded & {
    "amqp", "apcu", "calendar", "deepclone", "gd", "grpc", "imagick", "memcached",
    "mongodb", "mysqli", "pdo_mysql", "pdo_sqlite", "protobuf", "simplexml",
    "soap", "sqlite3", "xmlreader", "xmlwriter", "yaml",
}, loaded
PYDEFAULT


# Build the full catalog together once to catch static-link conflicts.
# The expanded profile above covers repeated clean offline builds.
cp "$root/expanded.yaml" "$root/modernphp.yaml"
select_full_catalog
"$cli" lock --config "$root/modernphp.yaml"
build extension-catalog
MODERNPHP_EXPECTED_PHP=modernphp-updated tests/integration/smoke.sh "$root/dist/app"
if [ -n "${MODERNPHP_SCAN_INPUT_DIR:-}" ]; then
  bundle="$root/dist/app/$(readlink "$root/dist/app/current")"
  mkdir -p "$MODERNPHP_SCAN_INPUT_DIR"
  cp "$bundle/sbom.cdx.json" "$bundle/manifest.json" "$MODERNPHP_SCAN_INPUT_DIR/"
fi
