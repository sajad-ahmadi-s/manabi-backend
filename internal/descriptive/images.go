// Package descriptive owns descriptive-answer file and mark validation.
package descriptive

import (
	"bytes"
	"errors"
	"fmt"
	"math/big"
)

const (
	MaximumImageBytes        int64 = 10 << 20
	MaximumImageCount              = 20
	MaximumAttemptImageBytes       = 100 << 20
)

var ErrInvalidImage = errors.New("invalid answer image")

// ValidateImage validates an already-bounded byte stream using its actual
// signature rather than a client-provided content type.
func ValidateImage(content []byte, declaredMediaType string, existingCount int, existingBytes int64) error {
	if len(content) == 0 || int64(len(content)) > MaximumImageBytes || existingCount < 0 || existingCount >= MaximumImageCount || existingBytes < 0 || existingBytes+int64(len(content)) > MaximumAttemptImageBytes {
		return ErrInvalidImage
	}
	actualMediaType := sniffImage(content)
	if actualMediaType == "" || actualMediaType != declaredMediaType {
		return ErrInvalidImage
	}
	return nil
}

// ValidateScore preserves the distinction between an absent mark and a zero.
func ValidateScore(score *big.Rat) error {
	if score == nil {
		return nil
	}
	scaled := new(big.Rat).Mul(score, big.NewRat(100, 1))
	if score.Cmp(big.NewRat(0, 1)) < 0 || score.Cmp(big.NewRat(20, 1)) > 0 || !scaled.IsInt() {
		return fmt.Errorf("%w: score must be between 0 and 20 with at most two decimal places", ErrInvalidImage)
	}
	return nil
}

func sniffImage(content []byte) string {
	switch {
	case len(content) >= 3 && bytes.Equal(content[:3], []byte{0xff, 0xd8, 0xff}):
		return "image/jpeg"
	case len(content) >= 8 && bytes.Equal(content[:8], []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}):
		return "image/png"
	case len(content) >= 12 && bytes.Equal(content[:4], []byte("RIFF")) && bytes.Equal(content[8:12], []byte("WEBP")):
		return "image/webp"
	default:
		return ""
	}
}
