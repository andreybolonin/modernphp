#!/bin/sh
set -eu

bundle_root=${1:-dist/app}
expected_php=${MODERNPHP_EXPECTED_PHP:-modernphp-php}
generation=$(readlink "$bundle_root/current")
bundle=$(cd "$bundle_root/$generation" && pwd -P)
image=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["runtime_image"])' "$bundle/manifest.json")
python3 - "$bundle" <<'PY'
import hashlib
import json
import pathlib
import sys

bundle = pathlib.Path(sys.argv[1])
manifest = json.loads((bundle / "manifest.json").read_text())
assert hashlib.file_digest((bundle / "app").open("rb"), "sha256").hexdigest() == manifest["binary_sha256"]
assert set(manifest["requested_extensions"]) <= manifest["runtime"]["extensions"].keys()
assert manifest["runtime"]["zts"] is True
assert (bundle / "licenses" / "FrankenPHP.txt").is_file()
PY
docker run --rm -i --platform linux/amd64 --network none --user 65534:65534   -e XDG_DATA_HOME=/tmp/data -e XDG_CONFIG_HOME=/tmp/config -e "EXPECTED_PHP=$expected_php"   -v "$bundle/app:/modernphp:ro" "$image" sh -eu -c '
    /modernphp php-cli public/index.php > /tmp/php-output
    grep -Fqx "$EXPECTED_PHP" /tmp/php-output
    /modernphp php-server --listen 127.0.0.1:8080 >/tmp/server.log 2>&1 &
    server=$!
    trap "kill $server 2>/dev/null || true; cat /tmp/server.log >&2" EXIT
    cat > /tmp/check.php
    /modernphp php-cli /tmp/check.php
  ' <<'PHP'
<?php
$deadline = microtime(true) + 30;
$context = stream_context_create(['http' => ['timeout' => 1]]);
do {
    $php = @file_get_contents('http://127.0.0.1:8080/', false, $context);
    $asset = @file_get_contents('http://127.0.0.1:8080/hello.txt', false, $context);
    if ($php === getenv('EXPECTED_PHP') && $asset === "modernphp-static\n") {
        exit(0);
    }
    usleep(250000);
} while (microtime(true) < $deadline);
fwrite(STDERR, "Embedded PHP or static asset did not match\n");
exit(1);
PHP
