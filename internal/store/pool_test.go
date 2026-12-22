package store

import "testing"

func TestPoolIsFixedSize(t *testing.T) {
	cases := map[string]int32{
		"postgres://link@db/link":                   defaultPoolSize,
		"postgres://link@db/link?pool_max_conns=10": 10,
		"postgres://link@db/link?pool_min_conns=1":  defaultPoolSize,
	}
	for databaseURL, want := range cases {
		t.Run(databaseURL, func(t *testing.T) {
			cfg, err := poolConfig(databaseURL)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.MaxConns != want || cfg.MinConns != want {
				t.Errorf("max=%d min=%d, want both %d", cfg.MaxConns, cfg.MinConns, want)
			}
		})
	}
}
