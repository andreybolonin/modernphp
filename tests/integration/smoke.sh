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
if manifest["backend"] == "native":
    sbom = json.loads((bundle / "sbom.cdx.json").read_text())
    assert sbom["bomFormat"] == "CycloneDX" and sbom["specVersion"] == "1.6"
    root = sbom["metadata"]["component"]
    assert root["version"] == manifest["frankenphp_revision"]
    assert {"alg": "SHA-256", "content": manifest["binary_sha256"]} in root["hashes"]
    components = {component["bom-ref"]: component for component in sbom["components"]}
    assert len(components) == len(sbom["components"])
    assert any(ref.startswith("pkg:golang/github.com/caddyserver/caddy/") for ref in components)
    if "imagick" in manifest["requested_extensions"]:
        assert {"native:imagick-source", "native:imagemagick", "native:libjpeg", "native:libpng"} <= components.keys()
    else:
        assert not {"native:imagick-source", "native:imagemagick"} & components.keys()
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
if (extension_loaded('redis')) {
    $redis = new Redis();
    if ($redis->isConnected()) {
        throw new RuntimeException('Unexpected Redis connection');
    }
}
if (extension_loaded('calendar') && cal_days_in_month(CAL_GREGORIAN, 2, 2024) !== 29) {
    throw new RuntimeException('Calendar leap-year check failed');
}
if (extension_loaded('deepclone')) {
    $value = ['calendar' => [2024, 2, 29]];
    if (deepclone_from_array(deepclone_to_array($value)) !== $value) {
        throw new RuntimeException('DeepClone round-trip failed');
    }
}
if (extension_loaded('mysqli') && !str_contains(mysqli_get_client_info(), 'mysqlnd')) {
    throw new RuntimeException('MySQLi did not use mysqlnd');
}
if (extension_loaded('pdo_mysql') && !in_array('mysql', PDO::getAvailableDrivers(), true)) {
    throw new RuntimeException('PDO MySQL driver did not register');
}
if (extension_loaded('gd') && extension_loaded('imagick')) {
    $canvas = imagecreatetruecolor(2, 3);
    foreach (['PNG' => 'imagepng', 'JPEG' => 'imagejpeg'] as $format => $encode) {
        ob_start();
        $ok = $encode($canvas);
        $bytes = ob_get_clean();
        if (!$ok || $bytes === '') {
            throw new RuntimeException("GD cannot encode $format");
        }
        $decoded = new Imagick();
        $decoded->readImageBlob($bytes);
        if ($decoded->getImageFormat() !== $format ||
            $decoded->getImageWidth() !== 2 || $decoded->getImageHeight() !== 3) {
            throw new RuntimeException("Imagick could not read the $format image produced by GD");
        }
    }
}

if (extension_loaded('sqlite3') && (new SQLite3(':memory:'))->querySingle('SELECT 42') !== 42) {
    throw new RuntimeException('SQLite3 query failed');
}
if (extension_loaded('pdo_sqlite') && (new PDO('sqlite::memory:'))->query('SELECT 42')->fetchColumn() !== 42) {
    throw new RuntimeException('PDO SQLite query failed');
}

$xml = '<value>42</value>';
if (extension_loaded('simplexml') && (string) simplexml_load_string($xml) !== '42') {
    throw new RuntimeException('SimpleXML could not parse the document');
}
if (extension_loaded('xmlreader')) {
    $reader = new XMLReader();
    if (!$reader->XML($xml) || !$reader->read() || $reader->readString() !== '42') {
        throw new RuntimeException('XMLReader could not parse the document');
    }
}
if (extension_loaded('xmlwriter')) {
    $writer = new XMLWriter();
    $writer->openMemory();
    $writer->writeElement('value', '42');
    if ($writer->outputMemory() !== $xml) {
        throw new RuntimeException('XMLWriter could not write the document');
    }
}
if (extension_loaded('yaml') && yaml_parse("value: 42\n") !== ['value' => 42]) {
    throw new RuntimeException('YAML parse failed');
}
foreach ([
    'soap' => SoapServer::class,
    'memcached' => Memcached::class,
    'mongodb' => MongoDB\BSON\ObjectId::class,
    'amqp' => AMQPConnection::class,
    'grpc' => Grpc\Channel::class,
    'protobuf' => Google\Protobuf\Internal\Message::class,
] as $extension => $class) {
    if (extension_loaded($extension) && !class_exists($class, false)) {
        throw new RuntimeException("$extension did not register $class");
    }
}
if (extension_loaded('apcu') && !function_exists('apcu_store')) {
    throw new RuntimeException('APCu did not register apcu_store');
}

$deadline = microtime(true) + 30;
$context = stream_context_create(['http' => ['timeout' => 1]]);
do {
    $php = @file_get_contents('http://127.0.0.1:8080/', false, $context);
    $asset = @file_get_contents('http://127.0.0.1:8080/hello.txt', false, $context);
    if ($php === getenv('EXPECTED_PHP') && $asset === "modernphp-static\n") {
        $directoryContext = stream_context_create(['http' => ['timeout' => 1, 'ignore_errors' => true]]);
        $directory = file_get_contents('http://127.0.0.1:8080/acme/local/directory', false, $directoryContext);
        if ($directory === false) {
            throw new RuntimeException('Could not check the default ACME directory route');
        }
        $acme = json_decode($directory, true);
        if (isset($acme['newNonce'], $acme['newAccount'], $acme['newOrder'])) {
            throw new RuntimeException('The built-in PHP server exposed an ACME directory');
        }
        exit(0);
    }
    usleep(250000);
} while (microtime(true) < $deadline);
fwrite(STDERR, "Embedded PHP or static asset did not match\n");
exit(1);
PHP
