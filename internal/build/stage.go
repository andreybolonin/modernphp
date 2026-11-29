package build

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func stage(plan Plan, dst string) (string, error) {
	if !plan.Embed {
		return "", os.Mkdir(dst, 0755)
	}
	source, err := os.OpenRoot(plan.App)
	if err != nil {
		return "", err
	}
	defer source.Close()

	hash := sha256.New()
	err = fs.WalkDir(source.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := strings.ToLower(entry.Name())
		switch name {
		case ".git", ".svn", ".hg", ".ds_store", "node_modules":
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		for _, pattern := range plan.Exclude {
			if matched, _ := filepath.Match(pattern, path); matched {
				if entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
		}
		if name == ".ssh" || name == ".aws" || name == ".gnupg" || name == ".docker" || name == ".git-credentials" || name == ".env" || strings.HasPrefix(name, ".env.") || name == ".npmrc" || name == ".netrc" || name == ".pypirc" || name == "auth.json" || name == "id_rsa" || name == "id_ed25519" || name == "credentials" || strings.HasSuffix(name, ".pem") || strings.HasSuffix(name, ".key") || strings.HasSuffix(name, ".p12") || strings.HasSuffix(name, ".pfx") {
			return fmt.Errorf("credential-like file in application staging: %s", path)
		}

		target := filepath.Join(dst, filepath.FromSlash(path))
		if entry.IsDir() {
			fmt.Fprintf(hash, "dir:%q\n", path)
			return os.Mkdir(target, 0755)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("application entry must be a regular file or directory: %s", path)
		}
		input, err := source.Open(path)
		if err != nil {
			return err
		}
		defer input.Close()
		info, err := input.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("application entry changed: %s", path)
		}
		mode := fs.FileMode(0644)
		if info.Mode()&0111 != 0 {
			mode = 0755
		}
		output, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return err
		}
		content := sha256.New()
		_, copyErr := io.Copy(io.MultiWriter(output, content), input)
		closeErr := output.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		fmt.Fprintf(hash, "file:%q:%o:%x\n", path, mode, content.Sum(nil))
		return nil
	})
	return hex.EncodeToString(hash.Sum(nil)), err
}

func digestFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	_, err = io.Copy(hash, file)
	return hex.EncodeToString(hash.Sum(nil)), err
}
