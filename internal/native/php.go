package native

import (
	"fmt"
	"slices"
)

const DefaultPHPVersion = "8.5.13"

type PHPRelease struct {
	Version              string
	sha256               string
	license              string
	picFlag              string
	zendLicense          bool
	restrictedExtensions []string
}

var phpReleases = map[string]PHPRelease{
	DefaultPHPVersion: {Version: DefaultPHPVersion, sha256: "3aeb20a7e667e197929747f76047409196f91f0172357439319cba344df8b3e1", license: "PHP-3.01 AND Zend-2.0", zendLicense: true, picFlag: "--with-pic"},
	"8.6.0":           {Version: "8.6.0", sha256: "62337dccde3d9fcc39797d4529f42637613036eaf3875353c206874e5813a3c1", license: "BSD-3-Clause", picFlag: "--enable-pic", restrictedExtensions: []string{"bcmath", "ctype", "filter", "opcache", "session", "tokenizer"}},
}

func ResolvePHPVersion(version string) (PHPRelease, error) {
	if version == "8.5" {
		version = DefaultPHPVersion
	}
	release, ok := phpReleases[version]
	if !ok {
		return PHPRelease{}, fmt.Errorf("unsupported PHP version %q; choose 8.5.13 or 8.6.0", version)
	}
	return release, nil
}

func (release PHPRelease) DefaultExtensions() []string {
	if release.restrictedExtensions != nil {
		return slices.Clone(release.restrictedExtensions)
	}
	return DefaultExtensions()
}

const phpPrefix = "/opt/modernphp/php"

// PHPBootstrap is the first native recipe, independent of extension libraries
// and of FrankenPHP linking.
func PHPBootstrap(release PHPRelease) Recipe {
	return Recipe{
		ID: "php-bootstrap", InstallPath: "/install" + phpPrefix, Version: release.Version, Revision: 1,
		Source:       "https://www.php.net/distributions/php-" + release.Version + ".tar.gz",
		SourceSHA256: release.sha256,
		License:      release.license,
		Outputs:      []string{"bin/php", "bin/php-config", "lib/libphp.a", "include/php/main/php.h", "licenses/PHP.txt"},
		Commands: [][]string{
			{"./configure", "--prefix=" + phpPrefix, "--disable-all", "--disable-cgi", "--disable-phpdbg",
				"--enable-cli", "--enable-zts", "--enable-embed=static", release.picFlag, "--without-pear",
				"--disable-zend-signals", "--enable-filter", "--enable-session", "--enable-tokenizer"},
			{"make", "-j4"},
			{"make", "install", "INSTALL_ROOT=/install"},
			{"mkdir", "-p", "/install" + phpPrefix + "/licenses"},
			{"cp", "LICENSE", "/install" + phpPrefix + "/licenses/PHP.txt"},
			{"/install" + phpPrefix + "/bin/php", "-n", "-r",
				"exit(PHP_VERSION === '" + release.Version + "' && PHP_ZTS && extension_loaded('filter') && extension_loaded('session') && extension_loaded('tokenizer') ? 0 : 1);"},
		},
	}
}
