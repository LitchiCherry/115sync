package store

import (
	"context"
	"time"
)

func (s *Store) Init115Cooldown(ctx context.Context) error {
	_, err := s.writeDB.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS pan115_cooldown (uid TEXT PRIMARY KEY, until_ms INTEGER NOT NULL)")
	return err
}
func (s *Store) Load115Cooldown(ctx context.Context, uid string) (time.Time, error) {
	var ms int64
	err := s.readDB.QueryRowContext(ctx, "SELECT COALESCE(MAX(until_ms),0) FROM pan115_cooldown WHERE uid=?", uid).Scan(&ms)
	return time.UnixMilli(ms), err
}
func (s *Store) Save115Cooldown(ctx context.Context, uid string, until time.Time) error {
	_, err := s.writeDB.ExecContext(ctx, "INSERT INTO pan115_cooldown(uid,until_ms) VALUES(?,?) ON CONFLICT(uid) DO UPDATE SET until_ms=max(until_ms,excluded.until_ms)", uid, until.UnixMilli())
	return err
}
