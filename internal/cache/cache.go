package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/kgh852/link/internal/links"
)

const (
	dialTimeout = 250 * time.Millisecond
	ioTimeout   = 250 * time.Millisecond
	maxRetries  = 1
	dialRetries = 1
)

func Open(redisURL string) (*redis.Client, error) {
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, fmt.Errorf("redis: parse url: %w", err)
	}
	opts.DialTimeout = dialTimeout
	opts.ReadTimeout = ioTimeout
	opts.WriteTimeout = ioTimeout
	opts.MaxRetries = maxRetries
	opts.DialerRetries = dialRetries
	return redis.NewClient(opts), nil
}

type Links struct {
	client *redis.Client
	ttl    time.Duration
	prefix string
}

func NewLinks(client *redis.Client, ttl time.Duration, prefix string) *Links {
	return &Links{client: client, ttl: ttl, prefix: prefix}
}

func (c *Links) Get(ctx context.Context, code string) (links.Link, bool, error) {
	raw, err := c.client.Get(ctx, c.key(code)).Bytes()
	if errors.Is(err, redis.Nil) {
		return links.Link{}, false, nil
	}
	if err != nil {
		return links.Link{}, false, fmt.Errorf("redis get: %w", err)
	}
	var l links.Link
	if err := json.Unmarshal(raw, &l); err != nil {
		return links.Link{}, false, fmt.Errorf("redis decode: %w", err)
	}
	return l, true, nil
}

func (c *Links) Set(ctx context.Context, l links.Link) error {
	raw, err := json.Marshal(l)
	if err != nil {
		return fmt.Errorf("redis encode: %w", err)
	}
	if err := c.client.Set(ctx, c.key(l.Code), raw, c.ttl).Err(); err != nil {
		return fmt.Errorf("redis set: %w", err)
	}
	return nil
}

func (c *Links) Delete(ctx context.Context, code string) error {
	if err := c.client.Del(ctx, c.key(code)).Err(); err != nil {
		return fmt.Errorf("redis delete: %w", err)
	}
	return nil
}

func (c *Links) key(code string) string {
	return c.prefix + code
}
