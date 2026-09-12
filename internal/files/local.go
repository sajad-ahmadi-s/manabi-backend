// Package files provides private object storage abstractions.
package files

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var (
	ErrInvalidObjectKey = errors.New("invalid storage object key")
	ErrObjectExists     = errors.New("storage object already exists")
	ErrObjectTooLarge   = errors.New("storage object exceeds size limit")
	ErrInvalidPDF       = errors.New("invalid PDF content")
)

const MaximumPDFBytes int64 = 25 << 20

// ValidatePDF accepts a bounded, actual PDF signature rather than trusting a
// browser-provided content type. Full malware scanning belongs at the object
// storage perimeter and is not substituted by this format check.
func ValidatePDF(content []byte) error {
	if len(content) < 5 || int64(len(content)) > MaximumPDFBytes || !bytes.HasPrefix(content, []byte("%PDF-")) {
		return ErrInvalidPDF
	}
	return nil
}

// Store is intentionally narrow: authorization and file metadata remain in
// feature repositories, while implementations only move opaque object bytes.
type Store interface {
	Put(context.Context, string, io.Reader, int64) ([sha256.Size]byte, int64, error)
	Open(context.Context, string) (io.ReadCloser, error)
	Delete(context.Context, string) error
}

// LocalStore writes private development objects below one controlled root.
type LocalStore struct {
	root string
}

// NewLocalStore creates the root with private directory permissions.
func NewLocalStore(root string) (*LocalStore, error) {
	if root == "" || !filepath.IsAbs(root) {
		return nil, ErrInvalidObjectKey
	}
	if err := os.MkdirAll(root, 0o750); err != nil {
		return nil, fmt.Errorf("create storage root: %w", err)
	}
	return &LocalStore{root: filepath.Clean(root)}, nil
}

// Put stores a new object exactly once while calculating its SHA-256 digest.
func (store *LocalStore) Put(ctx context.Context, key string, source io.Reader, maximumBytes int64) ([sha256.Size]byte, int64, error) {
	if maximumBytes <= 0 {
		return [sha256.Size]byte{}, 0, ErrObjectTooLarge
	}
	path, err := store.pathFor(key)
	if err != nil {
		return [sha256.Size]byte{}, 0, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return [sha256.Size]byte{}, 0, fmt.Errorf("create object directory: %w", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if errors.Is(err, os.ErrExist) {
		return [sha256.Size]byte{}, 0, ErrObjectExists
	}
	if err != nil {
		return [sha256.Size]byte{}, 0, fmt.Errorf("create object: %w", err)
	}
	completed := false
	defer func() {
		_ = file.Close()
		if !completed {
			_ = os.Remove(path)
		}
	}()

	hasher := sha256.New()
	buffer := make([]byte, 32*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return [sha256.Size]byte{}, 0, err
		}
		read, readErr := source.Read(buffer)
		if read > 0 {
			total += int64(read)
			if total > maximumBytes {
				return [sha256.Size]byte{}, 0, ErrObjectTooLarge
			}
			if _, err := hasher.Write(buffer[:read]); err != nil {
				return [sha256.Size]byte{}, 0, fmt.Errorf("hash object: %w", err)
			}
			if _, err := file.Write(buffer[:read]); err != nil {
				return [sha256.Size]byte{}, 0, fmt.Errorf("write object: %w", err)
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return [sha256.Size]byte{}, 0, fmt.Errorf("read object: %w", readErr)
		}
	}
	if err := file.Sync(); err != nil {
		return [sha256.Size]byte{}, 0, fmt.Errorf("sync object: %w", err)
	}
	var digest [sha256.Size]byte
	copy(digest[:], hasher.Sum(nil))
	completed = true
	return digest, total, nil
}

// Open returns a private object for an already-authorized caller.
func (store *LocalStore) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := store.pathFor(key)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open object: %w", err)
	}
	return file, nil
}

// Delete removes an already-authorized object. Missing objects are harmless for cleanup jobs.
func (store *LocalStore) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path, err := store.pathFor(key)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete object: %w", err)
	}
	return nil
}

func (store *LocalStore) pathFor(key string) (string, error) {
	if key == "" || strings.HasPrefix(key, "/") || strings.Contains(key, "\\") {
		return "", ErrInvalidObjectKey
	}
	for _, segment := range strings.Split(key, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", ErrInvalidObjectKey
		}
	}
	path := filepath.Join(store.root, filepath.FromSlash(key))
	relative, err := filepath.Rel(store.root, path)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", ErrInvalidObjectKey
	}
	return path, nil
}
