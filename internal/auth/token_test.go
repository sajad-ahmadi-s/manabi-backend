package auth

import (
	"strings"
	"testing"
	"time"
)

func TestTokensIssueAndParseAccessToken(t *testing.T) {
	now := time.Date(2026, time.September, 11, 12, 0, 0, 0, time.UTC)
	tokens := NewTokens("test-issuer", []byte("this-is-a-long-enough-signing-key-for-tests"), time.Minute, time.Hour)
	tokens.now = func() time.Time { return now }

	encoded, expiresAt, err := tokens.IssueAccess(Account{ID: "11c4dcef-a27f-4b21-bc02-9c39ad4d8888", Role: RoleStudent})
	if err != nil {
		t.Fatalf("IssueAccess() error = %v", err)
	}
	if !expiresAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("expiry = %s, want %s", expiresAt, now.Add(time.Minute))
	}
	account, err := tokens.ParseAccess(encoded)
	if err != nil {
		t.Fatalf("ParseAccess() error = %v", err)
	}
	if account.ID != "11c4dcef-a27f-4b21-bc02-9c39ad4d8888" || account.Role != RoleStudent {
		t.Fatalf("ParseAccess() account = %#v", account)
	}
}

func TestTokensRejectTamperedAccessToken(t *testing.T) {
	tokens := NewTokens("test-issuer", []byte("this-is-a-long-enough-signing-key-for-tests"), time.Minute, time.Hour)
	encoded, _, err := tokens.IssueAccess(Account{ID: "11c4dcef-a27f-4b21-bc02-9c39ad4d8888", Role: RoleStudent})
	if err != nil {
		t.Fatalf("IssueAccess() error = %v", err)
	}
	// Change a full signature character. The final character can contain padding bits.
	index := strings.LastIndexByte(encoded, '.') + 1
	replacement := "A"
	if encoded[index] == 'A' {
		replacement = "B"
	}
	tampered := encoded[:index] + replacement + encoded[index+1:]
	if _, err := tokens.ParseAccess(tampered); err == nil {
		t.Fatal("ParseAccess() error = nil for tampered token")
	}
}

func TestRandomUUIDHasRFC4122Shape(t *testing.T) {
	identifier, err := randomUUID()
	if err != nil {
		t.Fatalf("randomUUID() error = %v", err)
	}
	if len(identifier) != 36 || identifier[14] != '4' || !strings.Contains(identifier, "-") {
		t.Fatalf("randomUUID() = %q, want RFC 4122 version 4 UUID", identifier)
	}
}
