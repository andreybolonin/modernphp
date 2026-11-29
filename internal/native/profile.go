package native

import (
	"slices"
	"strings"
)

const dependencyRoot = "/opt/modernphp/deps/"

func Profile() ([]Recipe, Recipe, []string) {
	recipes := []Recipe{
		Zlib(), Libzip(), openssl(), curl(), icu(), libpq(), libxml2(), oniguruma(), sodium(), redisSource(),
	}
	var libraries []string
	for _, recipe := range recipes {
		if recipe.ID != "redis-source" {
			libraries = append(libraries, recipe.ID)
		}
	}
	slices.Sort(libraries)
	php := PHPBootstrap()
	php.ID = "php-profile"
	php.Dependencies = append(slices.Clone(libraries), "redis-source")
	php.Outputs = append(php.Outputs, "licenses/Zend.txt", "licenses/Redis.txt")
	cfg := php.Commands[0]
	cfg = append(cfg, "--disable-zend-signals", "--disable-zend-max-execution-timers", "--disable-opcache-jit",
		"--with-openssl", "--with-curl", "--enable-mbstring", "--enable-intl", "--enable-pdo", "--with-pdo-pgsql",
		"--enable-redis", "--with-zip", "--with-sodium", "--enable-dom", "--enable-xml", "--with-libxml", "--enable-pcntl", "--enable-sockets")
	var pc []string
	for _, id := range libraries {
		pc = append(pc, dependencyRoot+id+"/lib/pkgconfig")
	}
	php.Commands = append([][]string{
		{"cp", "-r", dependencyRoot + "redis-source", "ext/redis"},
		// AC_CHECK_LIB places its fifth argument after the probe object.
		// Keep libpq's static dependencies local to this check.
		{"/bin/sh", "-ec", `grep -Fq 'PHP_CHECK_LIBRARY([pq], [PQencryptPasswordConn],' build/php.m4
sed -i '/PHP_CHECK_LIBRARY(\[pq\], \[PQencryptPasswordConn\],/{s/PHP_CHECK_LIBRARY/AC_CHECK_LIB/;s/,,/, [:],/;}' build/php.m4
# Keep providers after the static archives that need them. EXTRA_LIBS is
# also recorded by php-config for the subsequent FrankenPHP link.
grep -Fxq 'EXTRA_LIBS="$EXTRA_LIBS $DLIBS $LIBS"' configure.ac
sed -i '/^EXTRA_LIBS="\$EXTRA_LIBS \$DLIBS \$LIBS"$/s/"$/ -lstdc++ -L\/opt\/modernphp\/deps\/zlib\/lib -lz"/' configure.ac`},
		{"./buildconf", "--force"},
		append([]string{"env", "PKG_CONFIG=pkg-config --static", "PKG_CONFIG_PATH=" + strings.Join(pc, ":"),
			"/bin/sh", "-c", `"$@" || {
	status=$?
	if test -f config.log; then cat config.log >&2; fi
	exit "$status"
}
`, "configure-php"}, cfg...),
	}, php.Commands[1:len(php.Commands)-1]...)
	php.Commands = append(php.Commands,
		[]string{"cp", "Zend/LICENSE", php.InstallPath + "/licenses/Zend.txt"},
		[]string{"cp", "ext/redis/LICENSE", php.InstallPath + "/licenses/Redis.txt"},
		[]string{php.InstallPath + "/bin/php", "-n", "-r",
			`if (PHP_VERSION !== '8.5.13' || !PHP_ZTS) exit(1);
foreach (explode(',', 'openssl,curl,mbstring,intl,pdo,pdo_pgsql,Zend OPcache,redis,zip,sodium,dom,xml,pcntl,sockets') as $name) {
 if (!extension_loaded($name)) { fwrite(STDERR, "missing $name\n"); exit(1); }
}`})
	return append(recipes, php), php, libraries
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
	r := library("openssl", "3.5.9",
		"https://github.com/openssl/openssl/releases/download/openssl-3.5.9/openssl-3.5.9.tar.gz",
		"603f5602e2eef00d77fbd429d34dcd5822bb301757a1bc9cdb24c670f1eb859a", "Apache-2.0")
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
