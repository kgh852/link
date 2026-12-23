package web_test

import (
	"testing"

	"github.com/kgh852/link/web"
)

func TestHumanBytes(t *testing.T) {
	cases := map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 1 << 20: "1.0 MiB", 3 << 20: "3.0 MiB", 5 << 30: "5.0 GiB", 3000 << 30: "3000.0 GiB"}
	for n, want := range cases {
		if got := web.HumanBytes(n); got != want {
			t.Errorf("%d: %q, want %q", n, got, want)
		}
	}
}
