package native

import (
	"fmt"
	"slices"
	"strings"
)

const dependencyRoot = "/opt/modernphp/deps/"

func DefaultExtensions() []string {
	return []string{"curl", "dom", "intl", "mbstring", "opcache", "openssl", "pcntl", "pdo", "pdo_pgsql", "redis", "sockets", "sodium", "xml", "zip"}
}

type extensionRecipe struct{ name, flag, library string }

var extensionRecipes = []extensionRecipe{
	{"openssl", "--with-openssl", "openssl"},
	{"curl", "--with-curl", "curl"},
	{"mbstring", "--enable-mbstring", "oniguruma"},
	{"intl", "--enable-intl", "icu"},
	{"pdo", "--enable-pdo", ""},
	{"pdo_pgsql", "--with-pdo-pgsql", "libpq"},
	{"mysqli", "--with-mysqli=mysqlnd", ""},
	{"pdo_mysql", "--with-pdo-mysql=mysqlnd", ""},
	{"gd", "--enable-gd", "libpng"},
	{"imagick", "--with-imagick=" + dependencyRoot + "imagemagick", "imagick-source"},
	{"deepclone", "--enable-deepclone", "deepclone-source"},
	{"redis", "--enable-redis", "redis-source"},
	{"zip", "--with-zip", "libzip"},
	{"sodium", "--with-sodium", "libsodium"},
	{"dom", "--enable-dom", "libxml2"},
	{"xml", "--enable-xml", "libxml2"},
	{"pcntl", "--enable-pcntl", ""},
	{"sockets", "--enable-sockets", ""},
	{"sqlite3", "--with-sqlite3", "sqlite"},
	{"pdo_sqlite", "--with-pdo-sqlite", "sqlite"},
	{"simplexml", "--enable-simplexml", "libxml2"},
	{"xmlreader", "--enable-xmlreader", "libxml2"},
	{"xmlwriter", "--enable-xmlwriter", "libxml2"},
	{"soap", "--enable-soap", "libxml2"},
	{"apcu", "--enable-apcu", "apcu-source"},
	{"memcached", "--enable-memcached", "memcached-source"},
	{"mongodb", "--enable-mongodb", "mongodb-source"},
	{"amqp", "--with-amqp", "amqp-source"},
	{"grpc", "--enable-grpc", "grpc-source"},
	{"protobuf", "--enable-protobuf", "protobuf-source"},
	{"yaml", "--with-yaml=" + dependencyRoot + "libyaml", "yaml-source"},
	{"opcache", "", ""},
	{"filter", "--enable-filter", ""},
	{"session", "--enable-session", ""},
	{"tokenizer", "--enable-tokenizer", ""},
	{"bcmath", "--enable-bcmath", ""},
	{"calendar", "--enable-calendar", ""},
	{"ctype", "--enable-ctype", ""},
	{"exif", "--enable-exif", ""},
	{"fileinfo", "--enable-fileinfo", ""},
	{"ftp", "--enable-ftp", ""},
	{"iconv", "--with-iconv", ""},
	{"posix", "--enable-posix", ""},
	{"shmop", "--enable-shmop", ""},
	{"sysvmsg", "--enable-sysvmsg", ""},
	{"sysvsem", "--enable-sysvsem", ""},
	{"sysvshm", "--enable-sysvshm", ""},
}

func Profile(release PHPRelease, extensions []string) ([]Recipe, Recipe, []string, error) {
	selections := make(map[string]bool, len(extensions))
	for _, name := range extensions {
		if !slices.ContainsFunc(extensionRecipes, func(ext extensionRecipe) bool { return ext.name == name }) {
			return nil, Recipe{}, nil, fmt.Errorf("unsupported native extension %q", name)
		}
		if release.restrictedExtensions != nil && !slices.Contains(release.restrictedExtensions, name) {
			return nil, Recipe{}, nil, fmt.Errorf("extension %q is unavailable for PHP %s; choose from %s", name, release.Version, strings.Join(release.restrictedExtensions, ", "))
		}
		selections[name] = true
	}

	// Enable the PHP modules required by PDO drivers and XMLReader.
	if selections["pdo_pgsql"] || selections["pdo_mysql"] || selections["pdo_sqlite"] {
		selections["pdo"] = true
	}
	if selections["xmlreader"] {
		selections["dom"] = true
	}
	registry := make(map[string]Recipe)
	recipesByName := []Recipe{Zlib(), Libzip(), openssl(), curl(), icu(), libpq(), libxml2(), oniguruma(), sodium(),
		redisSource(), png(), jpeg(), imageMagick(), imagickSource(), deepcloneSource(), sqlite(), libmemcached(), rabbitMQ(), libyaml()}
	for _, recipe := range append(recipesByName, extraExtensionSources()...) {
		registry[recipe.ID] = recipe
	}
	required := make(map[string]bool)
	var require func(string)
	require = func(id string) {
		if id == "" || required[id] {
			return
		}
		required[id] = true
		for _, dep := range registry[id].Dependencies {
			require(dep)
		}
	}

	php := PHPBootstrap(release)
	php.ID = "php-profile"
	cfg := slices.DeleteFunc(php.Commands[0], func(flag string) bool {
		return flag == "--enable-filter" || flag == "--enable-session" || flag == "--enable-tokenizer"
	})
	cfg = append(cfg, "--disable-zend-signals", "--disable-zend-max-execution-timers", "--disable-opcache-jit")
	for _, ext := range extensionRecipes {
		if selections[ext.name] {
			if ext.flag != "" {
				cfg = append(cfg, ext.flag)
			}
			require(ext.library)
		}
	}
	if selections["redis"] && !selections["session"] {
		cfg = append(cfg, "--disable-redis-session")
	}
	if selections["mysqli"] || selections["pdo_mysql"] {
		cfg = append(cfg, "--enable-mysqlnd", "--with-mysqlnd-ssl")
		require("openssl")
		require("zlib")
	}
	if selections["gd"] {
		cfg = append(cfg, "--with-jpeg")
		require("libjpeg")
	}
	if selections["imagick"] {
		require("imagemagick")
	}
	if selections["memcached"] {
		cfg = append(cfg, "--with-libmemcached-dir="+dependencyRoot+"libmemcached",
			"--with-zlib-dir="+dependencyRoot+"zlib", "--disable-memcached-sasl")
		if !selections["session"] {
			cfg = append(cfg, "--disable-memcached-session")
		}
		require("libmemcached")
		require("zlib")
	}
	if selections["mongodb"] {
		cfg = append(cfg, "--with-mongodb-ssl=openssl", "--with-mongodb-zlib=system",
			"--without-mongodb-system-libs", "--without-mongodb-snappy", "--without-mongodb-zstd",
			"--without-mongodb-sasl", "--without-mongodb-client-side-encryption")
		require("openssl")
		require("zlib")
	}
	if selections["amqp"] {
		// --disable-all also clears AMQP's default for its pkg-config lookup.
		cfg = append(cfg, "--with-librabbitmq-dir")
		require("librabbitmq")
	}
	if selections["grpc"] {
		require("zlib")
	}
	if selections["yaml"] {
		require("libyaml")
	}
	if required["libxml2"] {
		cfg = append(cfg, "--with-libxml")
	}
	if selections["ftp"] && !selections["openssl"] {
		cfg = append(cfg, "--without-ftp-ssl")
	}

	var ids []string
	for id := range required {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var recipes []Recipe
	var libraries, pc, tail []string
	for _, id := range ids {
		recipes = append(recipes, registry[id])
		if !strings.HasSuffix(id, "-source") {
			libraries = append(libraries, id)
			pc = append(pc, dependencyRoot+id+"/lib/pkgconfig")
		}
	}
	php.Dependencies = ids
	if selections["imagick"] {
		tail = append(tail, "-L"+dependencyRoot+"imagemagick/lib", "-lMagickWand-7.Q16", "-lMagickCore-7.Q16", "-pthread", "-ldl", "-lm")
	}
	if selections["gd"] || selections["imagick"] {
		tail = append(tail, "-L"+dependencyRoot+"libpng/lib", "-lpng16", "-L"+dependencyRoot+"libjpeg/lib", "-ljpeg")
	}
	if selections["memcached"] {
		tail = append(tail, "-L"+dependencyRoot+"libmemcached/lib", "-lmemcachedutil", "-lmemcached", "-lhashkit", "-lp9y")
	}
	if selections["amqp"] {
		tail = append(tail, "-L"+dependencyRoot+"librabbitmq/lib", "-lrabbitmq")
	}
	if selections["amqp"] || selections["mongodb"] {
		tail = append(tail, "-L"+dependencyRoot+"openssl/lib", "-lssl", "-lcrypto")
	}
	if required["icu"] || selections["memcached"] || selections["grpc"] {
		tail = append(tail, "-lstdc++")
	}
	if required["zlib"] {
		tail = append(tail, "-L"+dependencyRoot+"zlib/lib", "-lz")
	}

	var commands [][]string
	for _, id := range ids {
		if extension, ok := strings.CutSuffix(id, "-source"); ok {
			commands = append(commands, []string{"cp", "-r", dependencyRoot + id, "ext/" + extension})
		}
	}
	if selections["imagick"] {
		// Keep the other dependencies visible to PHP's configure checks.
		commands = append(commands, []string{"/bin/sh", "-ec", `file=ext/imagick/imagemagick.m4
grep -Fq 'export PKG_CONFIG_PATH="${IM_IMAGEMAGICK_PREFIX}/${PHP_LIBDIR}/pkgconfig"' "$file"
sed -i '/export PKG_CONFIG_PATH=/s|/pkgconfig"$|/pkgconfig${PKG_CONFIG_PATH:+:$PKG_CONFIG_PATH}"|' "$file"`})
	}
	if selections["pdo_pgsql"] {
		// AC_CHECK_LIB places the additional archives after the probe object.
		commands = append(commands, []string{"/bin/sh", "-ec", `grep -Fq 'PHP_CHECK_LIBRARY([pq], [PQencryptPasswordConn],' build/php.m4
sed -i '/PHP_CHECK_LIBRARY(\[pq\], \[PQencryptPasswordConn\],/{s/PHP_CHECK_LIBRARY/AC_CHECK_LIB/;s/,,/, [:],/;}' build/php.m4`})
	}
	if len(tail) != 0 {
		// The providers must follow the static archives in PHP and php-config.
		commands = append(commands, []string{"/bin/sh", "-ec", `grep -Fxq 'EXTRA_LIBS="$EXTRA_LIBS $DLIBS $LIBS"' configure.ac
sed -i '/^EXTRA_LIBS="\$EXTRA_LIBS \$DLIBS \$LIBS"$/s|"$| '"$1"'"|' configure.ac`, "link-providers", strings.Join(tail, " ")})
	}
	configureEnv := []string{"env", "PKG_CONFIG_PATH=" + strings.Join(pc, ":")}
	if selections["imagick"] {
		configureEnv = append(configureEnv, "ac_cv_func_omp_pause_resource_all=no")
	}
	commands = append(commands, []string{"./buildconf", "--force"},
		append(append(configureEnv,
			"/bin/sh", "-ec", `# AC_PATH_PROG preserves an absolute executable path.
export PKG_CONFIG=/tmp/modernphp-pkg-config
printf '%s\n' '#!/bin/sh' 'exec pkg-config --static "$@"' > "$PKG_CONFIG"
chmod +x "$PKG_CONFIG"
"$@" || {
	status=$?
	if test -f config.log; then cat config.log >&2; fi
	exit "$status"
}
`, "configure-php"), cfg...))
	php.Commands = append(commands, php.Commands[1:len(php.Commands)-1]...)
	if release.zendLicense {
		php.Outputs = append(php.Outputs, "licenses/Zend.txt")
		php.Commands = append(php.Commands, []string{"cp", "Zend/LICENSE", php.InstallPath + "/licenses/Zend.txt"})
	}
	for _, license := range []struct{ extension, input, output string }{
		{"amqp", "LICENSE", "AMQP.txt"},
		{"apcu", "LICENSE", "APCu.txt"},
		{"apcu", "NOTICE", "APCu-NOTICE.txt"},
		{"deepclone", "LICENSE", "DeepClone.txt"},
		{"grpc", "LICENSE", "gRPC.txt"},
		{"imagick", "LICENSE", "Imagick.txt"},
		{"memcached", "LICENSE", "Memcached.txt"},
		{"memcached", "fastlz/LICENSE", "Memcached-FastLZ.txt"},
		{"mongodb", "LICENSE", "MongoDB.txt"},
		{"mongodb", "THIRD_PARTY_NOTICES", "MongoDB-THIRD_PARTY_NOTICES.txt"},
		{"protobuf", "LICENSE", "Protobuf.txt"},
		{"redis", "LICENSE", "Redis.txt"},
		{"yaml", "LICENSE", "YAML.txt"},
	} {
		if selections[license.extension] {
			output := "licenses/" + license.output
			php.Outputs = append(php.Outputs, output)
			php.Commands = append(php.Commands, []string{"cp", "ext/" + license.extension + "/" + license.input, php.InstallPath + "/" + output})
		}
	}
	probe := []string{php.InstallPath + "/bin/php", "-n", "-r",
		`if (PHP_VERSION !== $argv[1] || !PHP_ZTS) exit(1);
foreach (array_slice($argv, 2) as $name) {
 if (!extension_loaded($name === 'opcache' ? 'Zend OPcache' : $name)) {
  fwrite(STDERR, "missing $name\n");
  exit(1);
 }
}`, "--", release.Version}
	php.Commands = append(php.Commands, append(probe, extensions...))
	return append(recipes, php), php, libraries, nil
}

func library(id, version, source, sum, license string) Recipe {
	return Recipe{ID: id, Version: version, Source: source, SourceSHA256: sum, License: license,
		InstallPath: "/install" + dependencyRoot + id, Revision: 1}
}

func (r Recipe) withLicense(file string) Recipe {
	dest := r.InstallPath + "/licenses/" + r.ID + ".txt"
	r.Outputs = append(r.Outputs, "licenses/"+r.ID+".txt")
	r.Commands = append(r.Commands, []string{"mkdir", "-p", r.InstallPath + "/licenses"}, []string{"cp", file, dest})
	return r
}

func autoconf(r Recipe, flags ...string) Recipe {
	prefix := dependencyRoot + r.ID
	r.Commands = [][]string{
		append([]string{"env", "CFLAGS=-O2 -fPIC", "./configure", "--prefix=" + prefix, "--libdir=" + prefix + "/lib", "--disable-shared", "--enable-static"}, flags...),
		{"make", "-j4"},
		{"make", "install", "DESTDIR=/install"},
	}
	return r
}

func openssl() Recipe {
	r := library("openssl", "3.5.10",
		"https://github.com/openssl/openssl/releases/download/openssl-3.5.10/openssl-3.5.10.tar.gz",
		"809c73022dfbda5dc7c6c6908cb838d59cbbace61c02f4e6b5cbf0b3c456ca03", "Apache-2.0")
	r.Outputs = []string{"lib/libssl.a", "lib/libcrypto.a", "include/openssl/ssl.h", "lib/pkgconfig/openssl.pc"}
	r.Commands = [][]string{
		{"./Configure", "no-shared", "no-tests", "no-docs", "no-module", "-fPIC",
			"--prefix=" + dependencyRoot + r.ID, "--libdir=lib", "--openssldir=/etc/ssl"},
		{"make", "-j4"},
		{"make", "install_sw", "DESTDIR=/install"},
	}
	return r.withLicense("LICENSE.txt")
}

func curl() Recipe {
	r := library("curl", "8.23.0", "https://curl.se/download/curl-8.23.0.tar.gz",
		"e3de77cfa6367083c776a26647fc9f633b538c06c3baa73d931a252ac8f72b49", "curl")
	r.Outputs = []string{"lib/libcurl.a", "include/curl/curl.h", "lib/pkgconfig/libcurl.pc"}
	r.Dependencies = []string{"openssl", "zlib"}
	r = autoconf(r, "--with-openssl="+dependencyRoot+"openssl", "--with-zlib="+dependencyRoot+"zlib",
		"--without-brotli", "--without-zstd", "--without-libpsl", "--without-nghttp2", "--without-libidn2",
		"--without-libssh2", "--disable-ldap", "--disable-ldaps", "--disable-manual")
	r.Commands[0] = slices.Insert(r.Commands[0], 2, "PKG_CONFIG_PATH="+dependencyRoot+"openssl/lib/pkgconfig:"+dependencyRoot+"zlib/lib/pkgconfig")
	return r.withLicense("COPYING")
}

func icu() Recipe {
	r := library("icu", "78.3", "https://github.com/unicode-org/icu/releases/download/release-78.3/icu4c-78.3-sources.tgz",
		"3a2e7a47604ba702f345878308e6fefeca612ee895cf4a5f222e7955fabfe0c0", "Unicode-3.0")
	r.Outputs = []string{"lib/libicuuc.a", "lib/libicui18n.a", "lib/libicudata.a", "lib/pkgconfig/icu-uc.pc"}
	r = autoconf(r, "--with-data-packaging=static", "--disable-tests", "--disable-samples")
	r.Commands[0][2] = "./source/configure"
	r.Commands[0] = slices.Insert(r.Commands[0], 2, "CXXFLAGS=-O2 -fPIC")
	return r.withLicense("LICENSE")
}

func libpq() Recipe {
	r := library("libpq", "18.7", "https://ftp.postgresql.org/pub/source/v18.7/postgresql-18.7.tar.gz",
		"19c2dc7d8520e10532d082b43c36c4d2dcc6cd9e40506c6f598e7338f84bbde7", "PostgreSQL")
	r.Outputs = []string{"lib/libpq.a", "lib/libpgcommon.a", "lib/libpgport.a", "include/libpq-fe.h", "include/libpq/libpq-fs.h", "lib/pkgconfig/libpq.pc"}
	r.Dependencies = []string{"openssl"}
	ssl := dependencyRoot + "openssl"
	r.Commands = [][]string{
		{"env", "CFLAGS=-O2 -fPIC", "PKG_CONFIG_PATH=" + ssl + "/lib/pkgconfig", "./configure",
			"--prefix=" + dependencyRoot + r.ID, "--with-ssl=openssl", "--without-icu", "--without-readline", "--without-zlib",
			"--with-includes=" + ssl + "/include", "--with-libraries=" + ssl + "/lib"},
		{"make", "-j4", "-C", "src/interfaces/libpq", "all-static-lib", "libpq.pc"},
		{"make", "-C", "src/interfaces/libpq", "install-lib-static", "install-lib-pc", "DESTDIR=/install"},
		// libpq references public encoding symbols. PostgreSQL's ordinary
		// frontend archive builds those symbols under private names.
		{"make", "-C", "src/common", "libpgcommon_shlib.a"},
		{"make", "-C", "src/port", "libpgport_shlib.a"},
		{"install", "-m", "644", "src/common/libpgcommon_shlib.a", r.InstallPath + "/lib/libpgcommon.a"},
		{"install", "-m", "644", "src/port/libpgport_shlib.a", r.InstallPath + "/lib/libpgport.a"},
		{"install", "-d", r.InstallPath + "/include/libpq"},
		{"install", "-m", "644", "src/interfaces/libpq/libpq-fe.h", "src/interfaces/libpq/libpq-events.h",
			"src/include/postgres_ext.h", r.InstallPath + "/include/"},
		{"install", "-m", "644", "src/include/libpq/libpq-fs.h", r.InstallPath + "/include/libpq/"},
		{"/bin/sh", "-ec", `printf '%s\n' '#include <libpq-fe.h>' '#include <libpq/libpq-fs.h>' \
  'int main(void) { return PQencryptPasswordConn(0, "test", "test", 0) != 0; }' \
  | cc -I"$1/include" -x c - -x none -o /tmp/libpq-probe \
       -L"$1/lib" -L"$2/lib" -lpq -lpgcommon -lpgport -lssl -lcrypto -pthread -ldl -lm`, "check-libpq", r.InstallPath, ssl},
	}
	return r.withLicense("COPYRIGHT")
}

func libxml2() Recipe {
	r := library("libxml2", "2.15.3", "https://codeload.github.com/GNOME/libxml2/tar.gz/refs/tags/v2.15.3",
		"5c6060277173270356c3f1c321a640ab629bdabc5e5ba9095b99e00759ba0c39", "MIT")
	r.Outputs = []string{"lib/libxml2.a", "include/libxml2/libxml/parser.h", "lib/pkgconfig/libxml-2.0.pc"}
	r.Commands = [][]string{
		{"cmake", "-S", ".", "-B", "build", "-DCMAKE_BUILD_TYPE=Release", "-DCMAKE_INSTALL_PREFIX=" + dependencyRoot + r.ID,
			"-DCMAKE_INSTALL_LIBDIR=lib", "-DBUILD_SHARED_LIBS=OFF", "-DCMAKE_POSITION_INDEPENDENT_CODE=ON",
			"-DLIBXML2_WITH_TESTS=OFF", "-DLIBXML2_WITH_PROGRAMS=OFF"},
		{"cmake", "--build", "build", "--parallel", "4"},
		{"cmake", "-E", "env", "DESTDIR=/install", "cmake", "--install", "build"},
	}
	return r.withLicense("Copyright")
}

func oniguruma() Recipe {
	r := library("oniguruma", "6.9.10", "https://github.com/kkos/oniguruma/releases/download/v6.9.10/onig-6.9.10.tar.gz",
		"2a5cfc5ae259e4e97f86b68dfffc152cdaffe94e2060b770cb827238d769fc05", "BSD-2-Clause")
	r.Outputs = []string{"lib/libonig.a", "include/oniguruma.h", "lib/pkgconfig/oniguruma.pc"}
	return autoconf(r).withLicense("COPYING")
}

func sodium() Recipe {
	r := library("libsodium", "1.0.21", "https://download.libsodium.org/libsodium/releases/libsodium-1.0.21.tar.gz",
		"9e4285c7a419e82dedb0be63a72eea357d6943bc3e28e6735bf600dd4883feaf", "ISC")
	r.Outputs = []string{"lib/libsodium.a", "include/sodium.h", "lib/pkgconfig/libsodium.pc"}
	return autoconf(r).withLicense("LICENSE")
}

func redisSource() Recipe {
	r := library("redis-source", "6.3.0", "https://codeload.github.com/phpredis/phpredis/tar.gz/refs/tags/6.3.0",
		"cb8f81df1a275599e4f8ddcfec7e1f65ed1953e6f5673649149fd680ebff4cad", "PHP-3.01")
	r.InstallPath = "/src"
	r.Outputs = []string{"config.m4", "redis.c", "LICENSE"}
	return r
}

func deepcloneSource() Recipe {
	r := library("deepclone-source", "0.8.13", "https://codeload.github.com/symfony/php-ext-deepclone/tar.gz/refs/tags/v0.8.13",
		"4747566a21b2219a9ccebe058a32dd56e9a030e2bc7e7e05a08582009081d377", "MIT")
	r.InstallPath = "/src"
	r.Outputs = []string{"config.m4", "deepclone.c", "deepclone_arginfo.h", "php_deepclone.h", "LICENSE"}
	return r
}
