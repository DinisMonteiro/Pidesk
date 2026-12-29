package files

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListAndRead(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "hello.txt"), []byte("olá mundo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bin.dat"), []byte{0x00, 0x01, 0x02}, 0o644); err != nil {
		t.Fatal(err)
	}

	listing, err := List(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(listing.Entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(listing.Entries))
	}
	if !listing.Entries[0].IsDir || listing.Entries[0].Name != "sub" {
		t.Fatalf("expected directories first, got %+v", listing.Entries[0])
	}

	subListing, err := List(root, "sub")
	if err != nil {
		t.Fatal(err)
	}
	if subListing.Path != "sub" || subListing.Parent != "" {
		t.Fatalf("unexpected sub listing: %+v", subListing)
	}

	content, err := Read(root, "hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	if content.Binary || content.Content != "olá mundo" {
		t.Fatalf("unexpected content: %+v", content)
	}

	binContent, err := Read(root, "bin.dat")
	if err != nil {
		t.Fatal(err)
	}
	if !binContent.Binary {
		t.Fatalf("expected binary detection: %+v", binContent)
	}
}

func TestPathTraversalBlocked(t *testing.T) {
	root := t.TempDir()
	if _, err := List(root, ".."); err == nil {
		t.Fatal("expected traversal to be rejected")
	}
	if _, err := List(root, "../../"); err == nil {
		t.Fatal("expected traversal to be rejected")
	}
	if _, err := Read(root, "../secret.txt"); err == nil {
		t.Fatal("expected traversal read to be rejected")
	}
}

func TestReadDirectoryRejected(t *testing.T) {
	root := t.TempDir()
	if _, err := Read(root, ""); err == nil {
		t.Fatal("expected reading the root directory to fail")
	}
}
