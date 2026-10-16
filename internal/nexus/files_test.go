package nexus

import (
	"strings"
	"testing"
)

func TestListAndDeleteStoredFile(t *testing.T) {
	files, err := OpenFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rec, err := files.Save("http://nexus.example:8081", Summary{
		Repository: "applications", Path: "chart.tgz", Name: "chart.tgz", ContentType: "application/x-tgz", Size: 4,
	}, strings.NewReader("tgz!"))
	if err != nil {
		t.Fatal(err)
	}
	got := files.List()
	if len(got) != 1 || got[0].ID != rec.ID || got[0].Bytes != 4 || got[0].Filename != "chart.tgz" || got[0].Repository != "applications" || got[0].Modified == "" {
		t.Fatalf("list %#v", got)
	}
	if err := files.Delete(rec.ID); err != nil {
		t.Fatal(err)
	}
	if len(files.List()) != 0 {
		t.Fatal("delete left a file")
	}
	if err := files.Delete(rec.ID); err != ErrNotFound {
		t.Fatalf("second delete %v", err)
	}
}
