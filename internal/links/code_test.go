package links_test

import (
	"errors"
	"regexp"
	"testing"

	"github.com/kgh852/link/internal/links"
)

func TestGenerateCodeIsSixBase62Characters(t *testing.T) {
	base62 := regexp.MustCompile(`^[0-9A-Za-z]{6}$`)
	seen := map[string]bool{}
	for range 1000 {
		code, err := links.GenerateCode()
		if err != nil {
			t.Fatal(err)
		}
		if !base62.MatchString(code) {
			t.Fatalf("code %q is not 6 base62 characters", code)
		}
		seen[code] = true
	}
	if len(seen) < 990 {
		t.Errorf("only %d distinct codes in 1000", len(seen))
	}
}

func TestValidateCode(t *testing.T) {
	cases := map[string]error{
		"blog":         nil,
		"my-trip_2026": nil,
		"x":            nil,
		"":             links.ErrInvalidCode,
		"has space":    links.ErrInvalidCode,
		"slash/in":     links.ErrInvalidCode,
		"ünicode":      links.ErrInvalidCode,
		"admin":        links.ErrReservedCode,
		"Admin":        links.ErrReservedCode,
		"healthz":      links.ErrReservedCode,
		"robots.txt":   links.ErrInvalidCode,
		"favicon.ico":  links.ErrInvalidCode,
	}
	for code, want := range cases {
		t.Run(code, func(t *testing.T) {
			if err := links.ValidateCode(code); !errors.Is(err, want) {
				t.Errorf("ValidateCode(%q) = %v, want %v", code, err, want)
			}
		})
	}
}

func TestValidateCodeRejectsOverlongCodes(t *testing.T) {
	long := make([]byte, 65)
	for i := range long {
		long[i] = 'a'
	}
	if err := links.ValidateCode(string(long)); !errors.Is(err, links.ErrInvalidCode) {
		t.Errorf("65-char code: %v", err)
	}
}
