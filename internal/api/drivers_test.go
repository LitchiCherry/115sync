package api

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/chenbin3625/OpenSync-fnOS/internal/config"
	"github.com/chenbin3625/OpenSync-fnOS/internal/fnos"
	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
	"github.com/chenbin3625/OpenSync-fnOS/internal/store"
)

func newDriversTestServer(t *testing.T) (*Server, *store.Store, *config.Cipher, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	cipher, err := config.LoadOrCreateCipher(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}
	st, err := store.Open(context.Background(), filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatalf("store open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	factory := provider.NewFactory(provider.GlobalConfigStorage(), nil, func(remoteID string, revision int64, expected, changes map[string]string) error {
		return st.UpdateRemoteConfig(context.Background(), cipher, remoteID, revision, expected, changes)
	})

	srv := NewServer(true, "/app/opensync", st, cipher, fnos.NewManager(true, []string{dir}))
	srv.SetRuntime(factory, nil)
	t.Cleanup(func() { srv.Close() })

	return srv, st, cipher, srv.Handler()
}
