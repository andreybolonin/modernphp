package native

// Libzip uses the zlib artifact from the current graph. Optional compression
// and crypto providers can be added as explicit dependencies.
func Libzip() Recipe {
	const prefix = "/opt/modernphp/deps/libzip"
	const zlib = "/opt/modernphp/deps/zlib"
	return Recipe{
		ID: "libzip", Version: "1.12.1", Revision: 1, InstallPath: "/install" + prefix,
		Source:       "https://libzip.org/download/libzip-1.12.1.tar.gz",
		SourceSHA256: "3b66fe92cbc768d8d4d16e1427bfb7399e15d9c2795c2fc482e7b30a6332a422",
		License:      "BSD-3-Clause", Dependencies: []string{"zlib"},
		Outputs: []string{"include/zip.h", "lib/libzip.a", "lib/pkgconfig/libzip.pc", "licenses/libzip.txt"},
		Commands: [][]string{
			{"cmake", "-S", ".", "-B", "build", "-DCMAKE_BUILD_TYPE=Release",
				"-DCMAKE_INSTALL_PREFIX=" + prefix, "-DCMAKE_INSTALL_LIBDIR=lib",
				"-DZLIB_LIBRARY=" + zlib + "/lib/libz.a", "-DZLIB_INCLUDE_DIR=" + zlib + "/include",
				"-DBUILD_SHARED_LIBS=OFF", "-DCMAKE_POSITION_INDEPENDENT_CODE=ON",
				"-DBUILD_TOOLS=OFF", "-DBUILD_REGRESS=OFF", "-DBUILD_OSSFUZZ=OFF", "-DBUILD_EXAMPLES=OFF", "-DBUILD_DOC=OFF",
				"-DENABLE_BZIP2=OFF", "-DENABLE_LZMA=OFF", "-DENABLE_ZSTD=OFF",
				"-DENABLE_OPENSSL=OFF", "-DENABLE_GNUTLS=OFF", "-DENABLE_COMMONCRYPTO=OFF", "-DENABLE_WINDOWS_CRYPTO=OFF"},
			{"cmake", "--build", "build", "--parallel", "4"},
			{"cmake", "-E", "env", "DESTDIR=/install", "cmake", "--install", "build"},
			{"mkdir", "-p", "/install" + prefix + "/licenses"},
			{"cp", "LICENSE", "/install" + prefix + "/licenses/libzip.txt"},
		},
	}
}
