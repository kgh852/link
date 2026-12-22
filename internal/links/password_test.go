package links_test

import (
	"strings"
	"testing"

	"github.com/kgh852/link/internal/links"
)

func TestPasswordHashVerifies(t *testing.T) {
	hash, err := links.HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("hash = %q, want argon2id with OWASP parameters", hash)
	}
	if !links.VerifyPassword(hash, "correct horse") {
		t.Error("right password rejected")
	}
	if links.VerifyPassword(hash, "correct horsE") {
		t.Error("wrong password accepted")
	}
}

func TestPasswordHashesAreSalted(t *testing.T) {
	a, _ := links.HashPassword("same")
	b, _ := links.HashPassword("same")
	if a == b {
		t.Error("two hashes of one password are equal")
	}
}

func TestVerifyRejectsMalformedHashes(t *testing.T) {
	for _, hash := range []string{"", "plain", "$argon2id$v=19$m=19456,t=2,p=1$bad", "$argon2i$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA"} {
		if links.VerifyPassword(hash, "anything") {
			t.Errorf("accepted %q", hash)
		}
	}
}
