package native

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckTar(t *testing.T) {
	for _, tc := range []struct {
		name   string
		member *tar.Header
		valid  bool
	}{
		{"regular file", &tar.Header{Name: "source/Makefile", Typeflag: tar.TypeReg, Mode: 0644}, true},
		{"traversal", &tar.Header{Name: "source/../outside", Typeflag: tar.TypeReg, Mode: 0644}, false},
		{"symlink", &tar.Header{Name: "source/link", Typeflag: tar.TypeSymlink, Linkname: "/outside"}, false},
		{"absolute", &tar.Header{Name: "/outside/Makefile", Typeflag: tar.TypeReg, Mode: 0644}, false},
		{"empty", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "source.tar.gz")
			f, err := os.Create(file)
			if err != nil {
				t.Fatal(err)
			}
			z := gzip.NewWriter(f)
			w := tar.NewWriter(z)
			if tc.member != nil {
				if err := w.WriteHeader(tc.member); err != nil {
					t.Fatal(err)
				}
			}
			for _, close := range []func() error{w.Close, z.Close, f.Close} {
				if err := close(); err != nil {
					t.Fatal(err)
				}
			}
			if err := checkTar(file); (err == nil) != tc.valid {
				t.Fatalf("valid = %v, got error %v", tc.valid, err)
			}
		})
	}
}
