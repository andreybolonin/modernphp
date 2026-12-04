package native

func sqlite() Recipe {
	r := library("sqlite", "3.54.1", "https://www.sqlite.org/2026/sqlite-autoconf-3540100.tar.gz",
		"926ef8d3eab93fbf6e06011901273eec076b25594a4e1cdadd50c987f4f6d64e", "blessing")
	r.Outputs = []string{"lib/libsqlite3.a", "include/sqlite3.h", "lib/pkgconfig/sqlite3.pc"}
	r = autoconf(r, "--enable-static-shell", "--disable-readline", "--disable-load-extension")
	// The SQLite shell uses zlib. The library does not use it.
	r.Commands = [][]string{
		{"sed", "-i", "s/@LDFLAGS_ZLIB@ //", "sqlite3.pc.in"},
		r.Commands[0],
		{"make", "-j4", "libsqlite3.a"},
		{"make", "install-lib", "install-headers", "install-pc", "DESTDIR=/install"},
	}
	r.Commands = append(r.Commands, []string{"/bin/sh", "-ec", `mkdir -p "$1/licenses"
sed -n '1,10p' sqlite3.h > "$1/licenses/sqlite.txt"`, "sqlite-license", r.InstallPath})
	r.Outputs = append(r.Outputs, "licenses/sqlite.txt")
	return r
}

func libyaml() Recipe {
	r := library("libyaml", "0.2.5", "https://pyyaml.org/download/libyaml/yaml-0.2.5.tar.gz",
		"c642ae9b75fee120b2d96c712538bd2cf283228d2337df2cf2988e3c02678ef4", "MIT")
	r.Outputs = []string{"lib/libyaml.a", "include/yaml.h", "lib/pkgconfig/yaml-0.1.pc"}
	return autoconf(r).withLicense("License")
}

func libmemcached() Recipe {
	r := library("libmemcached", "1.1.4", "https://codeload.github.com/awesomized/libmemcached/tar.gz/refs/tags/1.1.4",
		"c477e1f6510e1dc698e84f3717ce690a8f65b94c616ecaa62306cce0f5e3116a", "BSD-3-Clause")
	r.SourceExcludes = []string{"libmemcached-1.1.4/COPYING", "libmemcached-1.1.4/ChangeLog", "libmemcached-1.1.4/ChangeLog.md"}
	r.Outputs = []string{"lib/libmemcached.a", "lib/libmemcachedutil.a", "lib/libhashkit.a", "lib/libp9y.a",
		"include/libmemcached/memcached.h", "lib/pkgconfig/libmemcached.pc"}
	r = cmakeStaticLibrary(r, "-DBUILD_TESTING=OFF", "-DBUILD_DOCS=OFF",
		"-DENABLE_MEMASLAP=OFF", "-DENABLE_SASL=OFF", "-DENABLE_OPENSSL_CRYPTO=OFF")
	r.Commands = append([][]string{
		{"cp", "LICENSE", "COPYING"},
		{"cp", "ChangeLog-1.1.md", "ChangeLog.md"},
		{"cp", "ChangeLog-1.1.md", "ChangeLog"},
		{"/bin/sh", "-ec", `printf '%s\n' 'Libs.private: -lmemcached -lhashkit -lp9y -lstdc++ -pthread -ldl' >> support/libmemcached.pc.in`},
	}, r.Commands...)
	return r.withLicense("LICENSE")
}

func rabbitMQ() Recipe {
	r := library("librabbitmq", "0.17.0", "https://codeload.github.com/alanxz/rabbitmq-c/tar.gz/refs/tags/v0.17.0",
		"66c36901178c872565f732468e91688f6280c18810fe8b21a199d46347ba3a0c", "MIT")
	r.Dependencies = []string{"openssl"}
	r.Outputs = []string{"lib/librabbitmq.a", "include/rabbitmq-c/amqp.h", "lib/pkgconfig/librabbitmq.pc"}
	r = cmakeStaticLibrary(r, "-DBUILD_TESTING=OFF", "-DBUILD_STATIC_LIBS=ON",
		"-DENABLE_SSL_SUPPORT=ON", "-DOPENSSL_USE_STATIC_LIBS=TRUE", "-DOPENSSL_ROOT_DIR="+dependencyRoot+"openssl")
	return r.withLicense("LICENSE")
}

func cmakeStaticLibrary(r Recipe, options ...string) Recipe {
	r.Commands = [][]string{
		append([]string{"cmake", "-S", ".", "-B", "build", "-DCMAKE_BUILD_TYPE=Release",
			"-DCMAKE_INSTALL_PREFIX=" + dependencyRoot + r.ID, "-DCMAKE_INSTALL_LIBDIR=lib",
			"-DCMAKE_POSITION_INDEPENDENT_CODE=ON", "-DBUILD_SHARED_LIBS=OFF"}, options...),
		{"cmake", "--build", "build", "--parallel", "4"},
		{"cmake", "-E", "env", "DESTDIR=/install", "cmake", "--install", "build"},
	}
	return r
}

func peclSource(name, version, sum, license string, outputs ...string) Recipe {
	r := library(name+"-source", version, "https://pecl.php.net/get/"+name+"-"+version+".tgz", sum, license)
	r.SourceExcludes = []string{"package.xml"}
	r.InstallPath = "/src"
	r.Outputs = append([]string{"config.m4", "LICENSE"}, outputs...)
	return r
}

func extraExtensionSources() []Recipe {
	apcu := peclSource("apcu", "5.1.28", "ca9c1820810a168786f8048a4c3f8c9e3fd941407ad1553259fb2e30b5f057bf", "PHP-3.01", "NOTICE", "php_apc.h")
	memcached := peclSource("memcached", "3.4.0", "c163434eb0da97c8f45c7ad41d979d381f8b81c49402b1b90b063987fb37972e", "PHP-3.01 AND MIT", "php_memcached.h", "fastlz/LICENSE")
	mongodb := peclSource("mongodb", "2.5.10", "59a303f897de8cd865f0704ae35cc07ea7dec5b7f59cc674e0e4a2ca79cc4e12", "Apache-2.0", "THIRD_PARTY_NOTICES", "phongo.h")
	amqp := peclSource("amqp", "2.2.0", "5ae624bd785e299523f6132c204bd562cc73066dd33a10a12aa96389f55a4de7", "PHP-3.01", "php_amqp.h")
	grpc := peclSource("grpc", "1.86.0", "7a77368c2d056779c53d7e3446f704ca05db508fc12abff9bdfb184267950717", "Apache-2.0", "src/php/ext/grpc/php_grpc.h")
	grpc.Commands = [][]string{{"/bin/sh", "-ec", `# Keep BoringSSL headers and symbols separate from the OpenSSL recipe.
headers=third_party/boringssl-with-bazel/include
test -f "$headers/openssl/prefix_symbols.h"
mv "$headers/openssl" "$headers/modernphp-grpc-openssl"
find src include third_party -type f \( -name '*.c' -o -name '*.cc' -o -name '*.h' -o -name '*.inc' \) \
  -exec sed -i -E 's|([<"])openssl/|\1modernphp-grpc-openssl/|g' {} +
sed -i 's/-DOPENSSL_NO_ASM/-DBORINGSSL_PREFIX=modernphp_grpc -DOPENSSL_NO_ASM/' config.m4
# gRPC uses zlib for message compression.
sed -i '/^if test "$PHP_GRPC" != "no"; then$/a\
  PKG_CHECK_MODULES([MODERNPHP_GRPC_ZLIB], [zlib])\
  PHP_EVAL_INCLINE([$MODERNPHP_GRPC_ZLIB_CFLAGS])\
  PHP_EVAL_LIBLINE([$MODERNPHP_GRPC_ZLIB_LIBS], [GRPC_SHARED_LIBADD])' config.m4
# gRPC's restrictions apply only to its own sources. PHP intl needs RTTI.
sed -i -E '/^  C(XX)?FLAGS=/d' config.m4
sed -i '$i\
  PHP_ADD_MAKEFILE_FRAGMENT' config.m4
cat > Makefile.frag <<'EOF'
ext/grpc/%.lo: CFLAGS_CLEAN += -std=c11 -O2 -g0 -Wno-error=attributes
ext/grpc/%.lo: CXXFLAGS_CLEAN += -std=c++17 -fno-exceptions -fno-rtti -O2 -g0 -Wno-error=attributes
EOF
# PHP discovers built-in module headers at the extension root.
printf '%s\n' '#include "src/php/ext/grpc/php_grpc.h" /* phpext_grpc_ptr */' > php_grpc.h`}}
	grpc.Outputs = append(grpc.Outputs, "php_grpc.h")
	protobuf := peclSource("protobuf", "5.36.2", "f0a17c67de29df0fb0e5215a381df9b155125e1ace6252dd617bf16b4194dd5b", "BSD-3-Clause", "php_protobuf.h")
	protobuf.Commands = [][]string{{"/bin/sh", "-ec", `# The two extensions bundle different revisions of upb and utf8_range.
find . -type f \( -name '*.c' -o -name '*.h' -o -name '*.inc' \) \
  -exec sed -i -E \
  -e 's/(^|[^[:alnum:]_])(_?)upb_/\1\2mpb_/g' \
  -e 's/(^|[^[:alnum:]_])(google_+protobuf_+|utf8_range_(IsValid|ValidPrefix)|_?kUpb)/\1modernphp_protobuf_\2/g' {} +
sed -i -E 's/(^|[^[:alnum:]_])(kWyhashSalt|encode_(longlength|message)|jsondec_epochdays)/\1modernphp_protobuf_\2/g' php-upb.c php-upb.h
# Prefer Protobuf's header even if gRPC's directory appears first in -I.
sed -i 's|^#include "utf8_range.h"$|#include "third_party/utf8_range/utf8_range.h"|' php-upb.h`}}
	yaml := peclSource("yaml", "2.3.0", "bc8404807a3a4dc896b310af21a7f8063aa238424ff77f27eb6ffa88b5874b8a", "MIT", "php_yaml.h")
	return []Recipe{apcu, memcached, mongodb, amqp, grpc, protobuf, yaml}
}
