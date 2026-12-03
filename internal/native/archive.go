package native

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
)

func sourceExtract(recipe Recipe, file string) []string {
	args := []string{"tar", "--no-same-owner", "--strip-components=1"}
	if len(recipe.SourceExcludes) > 0 {
		args = append(args, "--anchored", "--no-wildcards")
		for _, path := range recipe.SourceExcludes {
			args = append(args, "--exclude="+path)
		}
	}
	return append(args, "-xzf", file)
}

func checkTar(file string, excludes ...string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	compressed, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer compressed.Close()

	reader := tar.NewReader(compressed)
	var root string
	var expanded int64
	var files int
	for {
		entry, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if entry.Typeflag == tar.TypeXGlobalHeader {
			// Git release archives carry the commit ID in a global comment.
			for key := range entry.PAXRecords {
				if key != "comment" {
					return fmt.Errorf("unsupported global archive attribute %q", key)
				}
			}
			continue
		}
		name := strings.TrimSuffix(entry.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.ContainsRune(name, '\\') {
			return fmt.Errorf("unsafe archive path %q", entry.Name)
		}
		const maxExpanded = 768 << 20
		if entry.Size < 0 || entry.Size > maxExpanded-expanded || files >= 100_000 {
			return errors.New("source archive exceeds extraction limits")
		}
		expanded += entry.Size
		files++
		if slices.Contains(excludes, name) && (entry.Typeflag == tar.TypeReg || entry.Typeflag == tar.TypeSymlink) {
			continue
		}
		top, _, hasParent := strings.Cut(name, "/")
		if root == "" {
			root = top
		}
		if top != root || (!hasParent && entry.Typeflag != tar.TypeDir) {
			return fmt.Errorf("archive requires one source directory: %q", entry.Name)
		}
		switch entry.Typeflag {
		case tar.TypeDir, tar.TypeReg:
		default:
			return fmt.Errorf("unsupported archive member %q", entry.Name)
		}
	}
	if root == "" {
		return errors.New("empty source archive")
	}
	return nil
}
