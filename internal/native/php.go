package native

const phpPrefix = "/opt/modernphp/php"

// PHPBootstrap is the first native recipe, independent of extension libraries
// and of FrankenPHP linking.
func PHPBootstrap() Recipe {
	return Recipe{
		ID: "php-bootstrap", InstallPath: "/install" + phpPrefix, Version: "8.5.13", Revision: 1,
		Source:       "https://www.php.net/distributions/php-8.5.13.tar.gz",
		SourceSHA256: "3aeb20a7e667e197929747f76047409196f91f0172357439319cba344df8b3e1",
		License:      "PHP-3.01 AND Zend-2.0",
		Outputs:      []string{"bin/php", "bin/php-config", "lib/libphp.a", "include/php/main/php.h", "licenses/PHP.txt"},
		Commands: [][]string{
			{"./configure", "--prefix=" + phpPrefix, "--disable-all", "--disable-cgi", "--disable-phpdbg",
				"--enable-cli", "--enable-zts", "--enable-embed=static", "--with-pic", "--without-pear",
				"--enable-filter", "--enable-session", "--enable-tokenizer"},
			{"make", "-j4"},
			{"make", "install", "INSTALL_ROOT=/install"},
			{"mkdir", "-p", "/install" + phpPrefix + "/licenses"},
			{"cp", "LICENSE", "/install" + phpPrefix + "/licenses/PHP.txt"},
			{"/install" + phpPrefix + "/bin/php", "-n", "-r",
				"exit(PHP_VERSION === '8.5.13' && PHP_ZTS && extension_loaded('filter') && extension_loaded('session') && extension_loaded('tokenizer') ? 0 : 1);"},
		},
	}
}
