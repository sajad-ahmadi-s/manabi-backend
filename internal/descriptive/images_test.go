package descriptive

import (
	"math/big"
	"testing"
)

func TestValidateImageRejectsDeclaredTypeMismatch(t *testing.T) {
	png := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}
	if err := ValidateImage(png, "image/jpeg", 0, 0); err == nil {
		t.Fatal("ValidateImage() error = nil, want mismatch rejection")
	}
}

func TestValidateScorePreservesZeroAndRejectsThreeDecimals(t *testing.T) {
	if err := ValidateScore(big.NewRat(0, 1)); err != nil {
		t.Fatalf("ValidateScore(0) error = %v", err)
	}
	if err := ValidateScore(big.NewRat(123, 1000)); err == nil {
		t.Fatal("ValidateScore(0.123) error = nil, want precision rejection")
	}
}
