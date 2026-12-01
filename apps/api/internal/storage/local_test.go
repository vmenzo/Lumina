package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lumina-imagehost/internal/config"
)

func newTestLocal(t *testing.T) (*LocalDriver, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "uploads")
	d, err := NewLocalDriver(&config.Config{LocalStoragePath: root, LocalSignSecret: "x"})
	if err != nil {
		t.Fatal(err)
	}
	return d, d.root
}

func TestLocalDeletePrunesEmptyParents(t *testing.T) {
	ctx := context.Background()
	d, root := newTestLocal(t)
	put := func(key string) {
		if err := d.Put(ctx, key, strings.NewReader("data"), 4, "image/png"); err != nil {
			t.Fatal(err)
		}
	}
	put("tmp/3f1c/a.png")
	put("blobs/ab/cd/one.png")
	put("blobs/ab/ef/two.png")

	if err := d.Delete(ctx, "tmp/3f1c/a.png"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "tmp")); !os.IsNotExist(err) {
		t.Fatalf("empty staging dirs were not pruned: %v", err)
	}
	if err := d.Delete(ctx, "blobs/ab/cd/one.png"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "blobs/ab/cd")); !os.IsNotExist(err) {
		t.Fatalf("empty shard dir was not pruned: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "blobs/ab/ef/two.png")); err != nil {
		t.Fatalf("sibling blob affected: %v", err)
	}
	if err := d.Delete(ctx, "blobs/ab/ef/two.png"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("storage root must survive: %v", err)
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Fatalf("root not empty after deleting everything: %v", entries)
	}
	// Deleting a missing key is not an error and keeps the root.
	if err := d.Delete(ctx, "tmp/none/x.png"); err != nil {
		t.Fatal(err)
	}
}

func TestLocalDeleteDoesNotPruneThroughSymlinks(t *testing.T) {
	ctx := context.Background()
	d, root := newTestLocal(t)
	outside := filepath.Join(filepath.Dir(root), "outside")
	if err := os.MkdirAll(filepath.Join(outside, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "sub", "f.png"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "lnk")); err != nil {
		t.Skip("symlinks unsupported:", err)
	}
	_ = d.Delete(ctx, "lnk/sub/f.png")
	if _, err := os.Stat(filepath.Join(outside, "sub")); err != nil {
		t.Fatalf("directory outside the storage root was removed: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "lnk")); err != nil {
		t.Fatalf("symlink inside root was removed: %v", err)
	}
}
