package links

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemoryKiB = 19456
	argonTime      = 2
	argonThreads   = 1
	argonKeyLen    = 32
	argonSaltLen   = 16
)

var argonPrefix = fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$", argon2.Version, argonMemoryKiB, argonTime, argonThreads)

func HashPassword(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("password salt: %w", err)
	}
	key := deriveKey(password, salt)
	return argonPrefix + encode(salt) + "$" + encode(key), nil
}

func VerifyPassword(hash, password string) bool {
	rest, ok := strings.CutPrefix(hash, argonPrefix)
	if !ok {
		return false
	}
	saltPart, keyPart, ok := strings.Cut(rest, "$")
	if !ok {
		return false
	}
	salt, saltErr := base64.RawStdEncoding.DecodeString(saltPart)
	key, keyErr := base64.RawStdEncoding.DecodeString(keyPart)
	if saltErr != nil || keyErr != nil || len(key) != argonKeyLen {
		return false
	}
	return subtle.ConstantTimeCompare(deriveKey(password, salt), key) == 1
}

func deriveKey(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)
}

func encode(b []byte) string {
	return base64.RawStdEncoding.EncodeToString(b)
}
