package engine

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
)

func TestLocalHashCheckpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "local-hashes.json")
	key := localHashKey{dev: 1, ino: 2, size: 3, mtimeNs: 4, ctimeNs: 5, algo: provider.HashSHA1}
	digest := strings.Repeat("ab", 20)
	before := NewLocalHashCache(2)
	before.storeLocked(key, digest)
	if err := before.saveCheckpoint(path, "boot-one"); err != nil {
		t.Fatal(err)
	}
	after := NewLocalHashCache(2)
	if err := after.loadCheckpoint(path, "boot-one"); err != nil {
		t.Fatal(err)
	}
	if got, ok := after.lookup(key); !ok || got != digest {
		t.Fatalf("restored digest = %q, %v", got, ok)
	}
	changed := key
	changed.ctimeNs++
	if _, ok := after.lookup(changed); ok {
		t.Fatal("checkpoint hit after file change")
	}
	reboot := NewLocalHashCache(2)
	if err := reboot.loadCheckpoint(path, "boot-two"); err != nil {
		t.Fatal(err)
	}
	if _, ok := reboot.lookup(key); ok {
		t.Fatal("checkpoint hit after reboot")
	}
}
