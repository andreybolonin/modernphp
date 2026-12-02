package native

func png() Recipe {
	r := library("libpng", "1.6.59", "https://codeload.github.com/pnggroup/libpng/tar.gz/refs/tags/v1.6.59",
		"2540302a1844ad2b2b501977abecfa850f265f97b78f065a712ab4074a89f5b5", "libpng-2.0")
	r.Dependencies = []string{"zlib"}
	r.Outputs = []string{"lib/libpng16.a", "include/png.h", "lib/pkgconfig/libpng16.pc"}
	zlib := dependencyRoot + "zlib"
	r.Commands = [][]string{
		{"cmake", "-S", ".", "-B", "build", "-DCMAKE_BUILD_TYPE=Release",
			"-DCMAKE_INSTALL_PREFIX=" + dependencyRoot + r.ID, "-DCMAKE_INSTALL_LIBDIR=lib",
			"-DCMAKE_POSITION_INDEPENDENT_CODE=ON", "-DPNG_SHARED=OFF", "-DPNG_STATIC=ON",
			"-DPNG_TESTS=OFF", "-DPNG_TOOLS=OFF",
			"-DZLIB_LIBRARY=" + zlib + "/lib/libz.a", "-DZLIB_INCLUDE_DIR=" + zlib + "/include"},
		{"cmake", "--build", "build", "--parallel", "4"},
		{"cmake", "-E", "env", "DESTDIR=/install", "cmake", "--install", "build"},
	}
	return r.withLicense("LICENSE")
}

func jpeg() Recipe {
	r := library("libjpeg", "3.2.1",
		"https://github.com/libjpeg-turbo/libjpeg-turbo/releases/download/3.2.1/libjpeg-turbo-3.2.1.tar.gz",
		"c27ad72a68da151177929aa969ae773a2da5ac2af9ce946079314fdac8cece7f", "IJG AND BSD-3-Clause AND Zlib")
	r.Outputs = []string{"lib/libjpeg.a", "include/jpeglib.h", "lib/pkgconfig/libjpeg.pc"}
	r.Commands = [][]string{
		{"cmake", "-S", ".", "-B", "build", "-DCMAKE_BUILD_TYPE=Release",
			"-DCMAKE_INSTALL_PREFIX=" + dependencyRoot + r.ID, "-DCMAKE_INSTALL_LIBDIR=lib",
			"-DCMAKE_POSITION_INDEPENDENT_CODE=ON", "-DENABLE_SHARED=OFF", "-DENABLE_STATIC=ON",
			"-DWITH_SIMD=OFF", "-DWITH_TURBOJPEG=OFF"},
		{"cmake", "--build", "build", "--parallel", "4"},
		{"cmake", "-E", "env", "DESTDIR=/install", "cmake", "--install", "build"},
	}
	r = r.withLicense("LICENSE.md")
	r.Outputs = append(r.Outputs, "licenses/README.ijg")
	r.Commands = append(r.Commands, []string{"cp", "README.ijg", r.InstallPath + "/licenses/README.ijg"})
	return r
}

func imageMagick() Recipe {
	r := library("imagemagick", "7.1.2-36",
		"https://codeload.github.com/ImageMagick/ImageMagick/tar.gz/refs/tags/7.1.2-36",
		"5ba807e38a6bcb7c3c96a166485e270c5017aaa6b166f0440dc4b2badf6e6167", "ImageMagick")
	r.Dependencies = []string{"libjpeg", "libpng", "zlib"}
	r.Outputs = []string{"lib/libMagickCore-7.Q16.a", "lib/libMagickWand-7.Q16.a", "include/ImageMagick-7/MagickWand/MagickWand.h"}
	r = autoconf(r, "--disable-openmp", "--disable-hdri", "--with-quantum-depth=16",
		"--without-modules", "--without-utilities", "--without-magick-plus-plus", "--without-perl", "--without-x",
		"--with-png", "--with-jpeg", "--with-zlib",
		"--without-bzlib", "--without-djvu", "--without-fontconfig", "--without-freetype", "--without-heic",
		"--without-jbig", "--without-jxl", "--without-lcms", "--without-lqr", "--without-lzma",
		"--without-openexr", "--without-openjp2", "--without-pango", "--without-raqm", "--without-raw",
		"--without-tiff", "--without-webp", "--without-xml", "--without-zstd")
	r.Commands[0] = append([]string{"env", "PKG_CONFIG=pkg-config --static",
		"PKG_CONFIG_PATH=" + dependencyRoot + "libpng/lib/pkgconfig:" + dependencyRoot + "libjpeg/lib/pkgconfig:" + dependencyRoot + "zlib/lib/pkgconfig"},
		r.Commands[0][1:]...)
	r = r.withLicense("LICENSE")
	r.Outputs = append(r.Outputs, "licenses/ImageMagick-NOTICE.txt")
	r.Commands = append(r.Commands, []string{"cp", "NOTICE", r.InstallPath + "/licenses/ImageMagick-NOTICE.txt"})
	return r
}

func imagickSource() Recipe {
	r := library("imagick-source", "3.8.1", "https://codeload.github.com/Imagick/imagick/tar.gz/refs/tags/3.8.1",
		"b0e9279ddf6e75a8c6b4068e16daec0475427dbca7ce2e144e30a51a88aa5ddc", "PHP-3.01")
	r.InstallPath = "/src"
	r.Outputs = []string{"config.m4", "imagick.c", "LICENSE"}
	return r
}
