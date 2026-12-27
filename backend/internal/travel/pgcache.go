package travel

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PGCache struct{ Pool *pgxpool.Pool }

func (c PGCache) Get(ctx context.Context, key string) ([]byte, bool, error) {
	var b []byte
	err := c.Pool.QueryRow(ctx, `SELECT value FROM provider_cache WHERE key = $1 AND expires_at > now()`, key).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	return b, err == nil, err
}

func (c PGCache) Put(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if _, err := c.Pool.Exec(ctx, `DELETE FROM provider_cache WHERE expires_at < now()`); err != nil {
		return err
	}
	_, err := c.Pool.Exec(ctx, `
		INSERT INTO provider_cache (key, value, expires_at) VALUES ($1, $2, $3)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, expires_at = EXCLUDED.expires_at`, key, value, time.Now().Add(ttl))
	return err
}

func (c PGCache) Take(ctx context.Context, provider, period string, limit int) (bool, error) {
	tag, err := c.Pool.Exec(ctx, `
		INSERT INTO provider_usage (provider, period, calls) VALUES ($1, $2, 1)
		ON CONFLICT (provider, period) DO UPDATE SET calls = provider_usage.calls + 1 WHERE provider_usage.calls < $3`, provider, period, limit)
	return tag.RowsAffected() == 1, err
}
