#!/usr/bin/env bash
set -euo pipefail

cli=$(realpath "${1:?Usage: benchmarks/staticphp.sh CLI RESULTS_DIR}")
mkdir -p "${2:?Missing results directory}"
results=$(realpath "$2")
root=$(mktemp -d)
builders=()
cleanup() {
  for builder in "${builders[@]}"; do
    docker buildx rm "$builder" >/dev/null 2>&1 || true
  done
  rm -rf "$root"
}
trap cleanup EXIT

test "$(uname -m)" = x86_64
test "$(docker info --format '{{.OSType}}/{{.Architecture}}')" = linux/x86_64
{
  git rev-parse HEAD
  uname -srmo
  lscpu
  free -h
  docker version
  docker buildx version
} >"$results/environment.txt"
printf '| Backend | Build | Wall time (s) | Executable (bytes) |\n|---|---|---:|---:|\n' >"$results/timings.md"

record() {
  local scenario=$1 expected=$2
  local log="$results/$backend-$scenario.log"
  if ! /usr/bin/time -p -o "$results/$backend-$scenario.time" \
      "$cli" build --config "$config" "${flags[@]}" >"$log" 2>&1; then
    tail -n 120 "$log"
    return 1
  fi
  local bundle="$dir/dist/upstream"
  MODERNPHP_EXPECTED_PHP="$expected" tests/integration/smoke.sh "$bundle" \
    >"$results/$backend-$scenario.smoke.log" 2>&1 || {
      cat "$results/$backend-$scenario.smoke.log"
      return 1
    }
  cp "$bundle/current/manifest.json" "$results/$backend-$scenario.manifest.json"
  printf '| %s | %s | %s | %s |\n' "$backend" "$scenario" \
    "$(awk '/^real / {print $2}' "$results/$backend-$scenario.time")" \
    "$(stat -Lc '%s' "$bundle/current/app")" | tee -a "$results/timings.md"
}

for backend in upstream native; do
  dir="$root/$backend"
  mkdir -p "$dir/fixtures"
  cp -R fixtures/php "$dir/fixtures/php"
  config="$dir/modernphp.yaml"
  sed "s/backend: upstream/backend: $backend/" modernphp.upstream.yaml >"$config"
  export MODERNPHP_CACHE_DIR="$dir/cache"
  builder="modernphp-bench-$backend-$$"
  docker buildx create --driver docker-container --name "$builder" >/dev/null
  builders+=("$builder")
  docker buildx inspect "$builder" --bootstrap >"$results/$backend-builder.log"
  export BUILDX_BUILDER="$builder"
  flags=()
  if [[ "$backend" == native ]]; then
    /usr/bin/time -p -o "$results/native-lock.time" "$cli" lock --config "$config"
    cp "$dir/modernphp.lock" "$results/modernphp.lock"
    flags+=(--locked)
  fi
  record cold modernphp-php
  record unchanged modernphp-php
  sed -i 's/modernphp-php/modernphp-updated/' "$dir/fixtures/php/public/index.php"
  record php-edit modernphp-updated
  if [[ "$backend" == native ]]; then
    cmp "$dir/modernphp.lock" "$results/modernphp.lock"
  fi
done
