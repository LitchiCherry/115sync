package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestPan115CooldownReopen(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "test.db")
	until := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	for i := 0; i < 2; i++ {
		st, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.Init115Cooldown(ctx); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err := st.Save115Cooldown(ctx, "7", until); err != nil {
				t.Fatal(err)
			}
			if err := st.Save115Cooldown(ctx, "7", time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := st.Load115Cooldown(ctx, "7"); err != nil || !got.Equal(until) {
			t.Fatal(got, err)
		}
		if got, err := st.Load115Cooldown(ctx, "8"); err != nil || got.After(time.Now()) {
			t.Fatal(got, err)
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
