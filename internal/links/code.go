package links

import (
	"crypto/rand"
	"math/big"
	"regexp"
	"strings"
)

const (
	generatedCodeLength = 6
	maxCodeLength       = 64
	base62              = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

var (
	codePattern   = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	reservedCodes = map[string]bool{
		"admin": true, "api": true, "auth": true, "static": true, "healthz": true, "readyz": true,
	}
)

func GenerateCode() (string, error) {
	max := big.NewInt(int64(len(base62)))
	code := make([]byte, generatedCodeLength)
	for i := range code {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		code[i] = base62[n.Int64()]
	}
	return string(code), nil
}

func ValidateCode(code string) error {
	if len(code) > maxCodeLength || !codePattern.MatchString(code) {
		return ErrInvalidCode
	}
	if reservedCodes[strings.ToLower(code)] {
		return ErrReservedCode
	}
	return nil
}
