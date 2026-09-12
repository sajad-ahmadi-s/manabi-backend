package auth

import "testing"

func TestPasswordHashRoundTrip(t *testing.T) {
	hash, err := hashPassword("CorrectHorseBattery42")
	if err != nil {
		t.Fatalf("hashPassword() error = %v", err)
	}
	if !verifyPassword("CorrectHorseBattery42", hash) {
		t.Fatal("verifyPassword() = false, want true")
	}
	if verifyPassword("IncorrectHorseBattery42", hash) {
		t.Fatal("verifyPassword() = true for incorrect password")
	}
}

func TestPasswordValidationRejectsWeakAndMalformedPasswords(t *testing.T) {
	for _, password := range []string{
		"short123",
		"letterswithoutdigits",
		"123456789012",
		"contains space123",
	} {
		if err := validatePassword(password); err == nil {
			t.Fatalf("validatePassword(%q) error = nil", password)
		}
	}
}
