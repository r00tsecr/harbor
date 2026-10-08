package library

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"harbor-asset/internal/fixtest"
	"harbor-asset/internal/harbor"
)

func TestEnsureStoresTarAndSkipsSecondPull(t *testing.T) {
	reg := fixtest.StartPlain(t)
	lib, err := Open(filepath.Join(t.TempDir(), "images"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	item, cached, err := lib.Ensure(ctx, reg.Client, reg.URL, fixtest.NginxRepo, fixtest.NginxTag, true, "")
	if err != nil || cached {
		t.Fatalf("first err=%v cached=%v", err, cached)
	}
	if _, err := os.Stat(filepath.Join(lib.Dir(), item.ID, "pull")); !os.IsNotExist(err) {
		t.Fatalf("pull workspace still present: %v", err)
	}
	if _, err := os.Stat(filepath.Join(lib.Dir(), item.ID, "image.tar")); err != nil {
		t.Fatal(err)
	}
	hits := reg.ManifestGets()
	again, cached, err := lib.Ensure(ctx, reg.Client, reg.URL, fixtest.NginxRepo, fixtest.NginxTag, true, "")
	if err != nil || !cached || again.ID != item.ID || reg.ManifestGets() != hits {
		t.Fatalf("second cached=%v hits %d->%d err=%v", cached, hits, reg.ManifestGets(), err)
	}
	f, got, err := lib.Open(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(f)
	_ = f.Close()
	if err != nil {
		t.Fatal(err)
	}
	fixtest.AssertImageTar(t, body)
	if got.Filename != Filename(fixtest.NginxRepo, fixtest.NginxTag) {
		t.Fatalf("filename %s", got.Filename)
	}
	listed := lib.List()
	if len(listed) != 1 || listed[0].ID != item.ID {
		t.Fatalf("list %#v", listed)
	}
	if err := lib.Delete(item.ID); err != nil {
		t.Fatal(err)
	}
	if len(lib.List()) != 0 {
		t.Fatalf("list after delete %#v", lib.List())
	}
	if _, _, err := lib.Open(item.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("open after delete %v", err)
	}
	if _, err := os.Stat(filepath.Join(lib.Dir(), item.ID)); !os.IsNotExist(err) {
		t.Fatalf("dir remains: %v", err)
	}
}

func TestEnsurePrivateWritesNothing(t *testing.T) {
	reg := fixtest.StartPlain(t)
	lib, err := Open(filepath.Join(t.TempDir(), "images"))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = lib.Ensure(context.Background(), reg.Client, reg.URL, fixtest.AppRepo, fixtest.AppTag, false, "")
	if !errors.Is(err, harbor.ErrAccessDenied) {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(lib.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 || reg.ManifestGets() != 0 {
		t.Fatalf("entries=%d manifests=%d", len(entries), reg.ManifestGets())
	}
}

func TestSweepRemovesUnfinishedPull(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "images")
	id := "0123456789abcdef0123456789abcdef"
	pull := filepath.Join(dir, id, "pull")
	if err := os.MkdirAll(pull, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pull, "layer.tar"), []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	lib, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, id)); !os.IsNotExist(err) {
		t.Fatalf("unfinished dir remains: %v", err)
	}
	if len(lib.List()) != 0 {
		t.Fatalf("list %#v", lib.List())
	}
	if err := lib.Delete("../" + id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("traversal delete %v", err)
	}
}
