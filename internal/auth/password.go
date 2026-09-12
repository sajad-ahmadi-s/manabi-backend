package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	passwordSaltBytes = 16
	passwordHashBytes = 32
)

type argonParameters struct {
	memory  uint32
	time    uint32
	threads uint8
	keyLen  uint32
}

var defaultArgonParameters = argonParameters{
	memory:  64 * 1024,
	time:    3,
	threads: 2,
	keyLen:  passwordHashBytes,
}

func validatePassword(password string) error {
	if !utf8.ValidString(password) || utf8.RuneCountInString(password) < 12 || len(password) > 128 {
		return ErrInvalidInput
	}
	letters := 0
	digits := 0
	for _, character := range password {
		if unicode.IsControl(character) || unicode.IsSpace(character) {
			return ErrInvalidInput
		}
		if unicode.IsLetter(character) {
			letters++
		}
		if unicode.IsDigit(character) {
			digits++
		}
	}
	if letters == 0 || digits == 0 {
		return ErrInvalidInput
	}
	return nil
}

func hashPassword(password string) (string, error) {
	if err := validatePassword(password); err != nil {
		return "", err
	}
	salt := make([]byte, passwordSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate password salt: %w", err)
	}
	hash := argon2.IDKey([]byte(password), salt, defaultArgonParameters.time, defaultArgonParameters.memory, defaultArgonParameters.threads, defaultArgonParameters.keyLen)
	return encodePasswordHash(defaultArgonParameters, salt, hash), nil
}

func verifyPassword(password, encoded string) bool {
	parameters, salt, expectedHash, err := decodePasswordHash(encoded)
	if err != nil {
		return false
	}
	actualHash := argon2.IDKey([]byte(password), salt, parameters.time, parameters.memory, parameters.threads, parameters.keyLen)
	return subtle.ConstantTimeCompare(actualHash, expectedHash) == 1
}

// consumeUnknownPasswordCost keeps an unknown-account login attempt in the
// same expensive Argon2id class as a wrong-password attempt. Its result is
// deliberately discarded; callers must still return a generic error.
func consumeUnknownPasswordCost(password string) {
	argon2.IDKey(
		[]byte(password),
		[]byte("azmoon-saz-invalid"),
		defaultArgonParameters.time,
		defaultArgonParameters.memory,
		defaultArgonParameters.threads,
		defaultArgonParameters.keyLen,
	)
}

func encodePasswordHash(parameters argonParameters, salt, hash []byte) string {
	return fmt.Sprintf(
		"$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		parameters.memory,
		parameters.time,
		parameters.threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	)
}

func decodePasswordHash(encoded string) (argonParameters, []byte, []byte, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" {
		return argonParameters{}, nil, nil, fmt.Errorf("invalid Argon2id hash format")
	}

	parameters := argonParameters{keyLen: passwordHashBytes}
	for _, field := range strings.Split(parts[3], ",") {
		key, value, found := strings.Cut(field, "=")
		if !found {
			return argonParameters{}, nil, nil, fmt.Errorf("invalid Argon2id parameters")
		}
		parsed, err := strconv.ParseUint(value, 10, 32)
		if err != nil {
			return argonParameters{}, nil, nil, fmt.Errorf("invalid Argon2id parameter")
		}
		switch key {
		case "m":
			parameters.memory = uint32(parsed)
		case "t":
			parameters.time = uint32(parsed)
		case "p":
			if parsed == 0 || parsed > 255 {
				return argonParameters{}, nil, nil, fmt.Errorf("invalid Argon2id thread count")
			}
			parameters.threads = uint8(parsed)
		default:
			return argonParameters{}, nil, nil, fmt.Errorf("unknown Argon2id parameter")
		}
	}
	if parameters.memory < 8*1024 || parameters.memory > 512*1024 || parameters.time == 0 || parameters.time > 10 || parameters.threads == 0 {
		return argonParameters{}, nil, nil, fmt.Errorf("unsafe Argon2id parameters")
	}

	salt, err := base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if err != nil || len(salt) < passwordSaltBytes {
		return argonParameters{}, nil, nil, fmt.Errorf("invalid Argon2id salt")
	}
	hash, err := base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if err != nil || len(hash) != passwordHashBytes {
		return argonParameters{}, nil, nil, fmt.Errorf("invalid Argon2id hash")
	}
	return parameters, salt, hash, nil
}
