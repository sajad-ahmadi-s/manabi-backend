package files

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestLocalStorePreventsOverwriteAndPathTraversal(t *testing.T) {
	store, err := NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore() error = %v", err)
	}
	if _, _, err := store.Put(context.Background(), "../escape", strings.NewReader("data"), 10); !errors.Is(err, ErrInvalidObjectKey) {
		t.Fatalf("Put(path traversal) error = %v, want ErrInvalidObjectKey", err)
	}
	if _, _, err := store.Put(context.Background(), "booklets/object", strings.NewReader("data"), 10); err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	if _, _, err := store.Put(context.Background(), "booklets/object", strings.NewReader("data"), 10); !errors.Is(err, ErrObjectExists) {
		t.Fatalf("Put(existing) error = %v, want ErrObjectExists", err)
	}
	reader, err := store.Open(context.Background(), "booklets/object")
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer func() { _ = reader.Close() }()
	content, err := io.ReadAll(reader)
	if err != nil || string(content) != "data" {
		t.Fatalf("Open() content = %q, error = %v", content, err)
	}
}

func TestValidatePDFRejectsNonPDFContent(t *testing.T) {
	if err := ValidatePDF([]byte("not a PDF")); !errors.Is(err, ErrInvalidPDF) {
		t.Fatalf("ValidatePDF() error = %v, want ErrInvalidPDF", err)
	}
	if err := ValidatePDF([]byte("%PDF-1.7\n")); err != nil {
		t.Fatalf("ValidatePDF() error = %v", err)
	}
}
