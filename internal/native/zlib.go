package native

// Zlib is an independently cached leaf used by several of the P1 libraries.
func Zlib() Recipe {
	const prefix = "/opt/modernphp/deps/zlib"
	const installed = "/install" + prefix
	return Recipe{
		ID: "zlib", Version: "1.4", Revision: 1, InstallPath: installed,
		Source:       "https://github.com/madler/zlib/releases/download/v1.4/zlib-1.4.tar.gz",
		SourceSHA256: "02dd159783677a749c04adbdd02b55b8a2bcc7e054f51b76b549199a916ad584",
		License:      "Zlib",
		Outputs:      []string{"include/zlib.h", "lib/libz.a", "lib/pkgconfig/zlib.pc", "licenses/Zlib.txt"},
		Commands: [][]string{
			{"env", "CFLAGS=-O2 -fPIC", "./configure", "--prefix=" + prefix, "--static"},
			{"make", "-j4"},
			{"make", "test"},
			{"make", "install", "DESTDIR=/install"},
			{"mkdir", "-p", installed + "/licenses"},
			{"cp", "LICENSE", installed + "/licenses/Zlib.txt"},
		},
	}
}
