#!/bin/sh
set -eu

if [ "$(uname -s)/$(uname -m)" != Linux/x86_64 ] ||
   [ "$(docker info --format '{{.OSType}}/{{.Architecture}}')" != linux/x86_64 ]; then
  echo "P1 release acceptance requires a Linux x86_64 host and Docker daemon" >&2
  exit 1
fi

cli=$(cd "$(dirname "$1")" && pwd -P)/$(basename "$1")
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT

cp modernphp.yaml "$root/modernphp.yaml"
mkdir -p "$root/fixtures"
cp -R fixtures/php "$root/fixtures/php"
export MODERNPHP_CACHE_DIR="$root/cache"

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

build cold
tests/integration/smoke.sh "$root/dist/app"
build warm
grep -q '^\[frankenphp\] cache hit' "$root/warm.log"
if grep -q 'cache miss' "$root/warm.log"; then
  echo "unexpected warm cache miss" >&2
  exit 1
fi

printf '%s\n' '<?php echo "modernphp-updated";' >"$root/fixtures/php/public/index.php"
build edited
grep -q '^\[frankenphp\] cache miss' "$root/edited.log"
grep -q '^\[php-profile\] cache hit' "$root/edited.log"
test "$(grep -c 'cache miss' "$root/edited.log")" = 1
MODERNPHP_EXPECTED_PHP=modernphp-updated tests/integration/smoke.sh "$root/dist/app"
cmp "$root/modernphp.lock" "$root/original.lock"
