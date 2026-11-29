package native

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEmbeddingIgnoresSourceTimestamps(t *testing.T) {
	app := t.TempDir()
	input := filepath.Join(app, "index.php")
	if err := os.WriteFile(input, []byte("<?php echo 'test';"), 0644); err != nil {
		t.Fatal(err)
	}
	before := filepath.Join(t.TempDir(), "embed")
	after := filepath.Join(t.TempDir(), "embed")
	if err := writeEmbedding(before, app); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(10000, 0)
	if err := os.Chtimes(input, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err := writeEmbedding(after, app); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"app.tar", "app_checksum.txt"} {
		first, err := os.ReadFile(filepath.Join(before, name))
		if err != nil {
			t.Fatal(err)
		}
		second, err := os.ReadFile(filepath.Join(after, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(first, second) {
			t.Fatalf("embedding depends on source timestamps: %s", name)
		}
	}
}
