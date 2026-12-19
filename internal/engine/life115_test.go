package engine

import (
	"context"
	"errors"
	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
	"testing"
	"time"
)

type test115Feed struct {
	changes []provider.Life115Change
	full    bool
	err     error
}

func (f test115Feed) CookieEventsEnabled() bool { return true }
func (f test115Feed) Life115(context.Context, string) ([]provider.Life115Change, string, bool, error) {
	return f.changes, "new", f.full, f.err
}

func TestPan115LifeScope(t *testing.T) {
	tree := map[string]RemoteEntry{"A": {EntryType: EntryDir, RemoteID: "10", RemoteParentID: "1", RelPath: "A"}, "A/file": {RemoteID: "20", RelPath: "A/file"}}
	dirs, ok := lifeParents(tree, []provider.Life115Change{{ID: "20", Parent: "1", Kind: 6}, {ID: "21", Parent: "10", Kind: 2}})
	if !ok || len(dirs) != 2 || dirs[0] != "" || dirs[1] != "A" {
		t.Fatal(dirs)
	}
	for _, e := range []provider.Life115Change{{ID: "10", Kind: 22}, {ID: "99", Parent: "500", Kind: 2}, {ID: "unknown", Kind: 22}} {
		if _, ok := lifeParents(tree, []provider.Life115Change{e}); ok {
			t.Fatal(e)
		}
	}
}
func TestPan115LifePoll(t *testing.T) {
	b := newCountingTreeBackend(provider.Capabilities{})
	b.addDir("A", time.Now())
	b.addFile("A/new", 3, time.Now())
	tree := map[string]RemoteEntry{"A": {EntryType: EntryDir, RemoteID: "10", RemoteParentID: "1", RelPath: "A"}}
	run := func(feed test115Feed) (map[string]RemoteEntry, string, bool, error) {
		m, n, f, _, err := lifeScan(t.Context(), feed, b, nil, tree, "old", false, nil, FileSizeFilter{}, false, false)
		return m, n, f, err
	}
	if m, n, f, err := run(test115Feed{}); err != nil || f || len(m) != 1 || n != "new" || b.ListCalls() != 0 {
		t.Fatal(m, n, f, err)
	}
	if m, n, f, err := run(test115Feed{changes: []provider.Life115Change{{ID: "9", Parent: "10", Kind: 2}}}); err != nil || f || m["A/new"].Size != 3 || n != "new" || b.ListCalls() != 1 {
		t.Fatal(m, n, f, err)
	}
	if _, n, _, err := run(test115Feed{err: provider.ErrRecoveryRequired}); err == nil || n != "old" || b.ListCalls() != 1 {
		t.Fatal(n, err)
	}
	if m, _, f, err := run(test115Feed{full: true}); err != nil || !f || len(m) != 2 {
		t.Fatal(m, f, err)
	}
	if err := confirm115Deletes(t.Context(), b, []Action{{Type: ActionDeleteLocal, RelPath: "A/new"}}, tree, false); !errors.Is(err, provider.ErrRemoteChanged) {
		t.Fatal(err)
	}
}
