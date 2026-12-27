package engine

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
)

func TestScanProgressCountsPagesBeforeListingCompletes(t *testing.T) {
	s := &Scheduler{}
	ctx, end := s.beginScanProgress(context.Background(), "task")
	defer end()
	reportRemoteListing(ctx, "", nil, true)
	if s.scanProgressSnapshot()["task"].Remote.Received {
		t.Fatal("an unanswered listing must not be reported as an empty directory")
	}
	listCtx := remoteListingContext(ctx, "")
	dirs, files := 0, 2
	provider.ReportListingProgress(listCtx, provider.ListingProgress{Page: 1, Dirs: &dirs, Files: &files})
	first := s.scanProgressSnapshot()["task"].Remote
	if !first.Received || first.Files != 2 || first.Done || first.DataAt == nil {
		t.Fatalf("page counts not visible during listing: %+v", first)
	}
	provider.ReportListingWait(listCtx, "waiting", time.Now().Add(time.Minute))
	waiting := s.scanProgressSnapshot()["task"].Remote
	if !waiting.DataAt.Equal(*first.DataAt) || waiting.Files != 2 {
		t.Fatal("waiting must not count as data arriving")
	}
	reportRemoteListing(ctx, "", []provider.RemoteEntry{{RelPath: "a"}, {RelPath: "b"}}, false)
	reportScanDone(ctx, false)
	final := s.scanProgressSnapshot()["task"].Remote
	if !final.Done || final.Files != 2 || final.Dirs != 1 || final.FinishedAt == nil {
		t.Fatalf("completed page data counted twice: %+v", final)
	}
	reportScanDone(ctx, false)
	if !s.scanProgressSnapshot()["task"].Remote.FinishedAt.Equal(*final.FinishedAt) {
		t.Fatal("a completed scan timestamp must remain stable")
	}
}

type scanCountStore struct {
	*mockStateStore
	countMu sync.Mutex
	saved   TaskScanProgress
}

func (s *scanCountStore) SaveTaskScanProgress(_ context.Context, _ string, raw json.RawMessage) error {
	s.countMu.Lock()
	defer s.countMu.Unlock()
	s.saved = TaskScanProgress{}
	return json.Unmarshal(raw, &s.saved)
}

func TestScanProgressBidirectionalDownloadPersistsCounts(t *testing.T) {
	root := t.TempDir()
	store := &scanCountStore{mockStateStore: newMockStateStore()}
	backend := newMockBackend(provider.Capabilities{HasFileID: true, PreferredHash: provider.HashMD5, DefaultConcurrency: 2})
	backend.seedFile("missing.txt", []byte("new"), time.Now())
	store.addTask(TaskSpec{
		ID: "counts", RemoteID: "rem-1", LocalPath: root, RemotePath: "/sync",
		Mode: ModeBidirectional, ConflictPolicy: ConflictKeepBothRenameLocal,
		DeletePolicy: DeletePropagate, Enabled: true, Concurrency: 2,
	})
	s := NewScheduler(store, backend, &mockEventSink{})
	defer s.Stop()
	runAndWait(t, s, "counts")
	if run := store.lastRun(); run.Status != RunStatusSuccess || run.DownloadedCnt != 1 {
		t.Fatalf("download run: %+v", run)
	}
	store.countMu.Lock()
	defer store.countMu.Unlock()
	for _, side := range []ScanSideProgress{store.saved.Local, store.saved.Remote} {
		if !side.Done || side.Files != 1 || side.Dirs != 1 || side.FinishedAt == nil {
			t.Fatalf("stale persisted totals: %+v", side)
		}
	}
}

func TestScanProgressRecountsIndependentTrees(t *testing.T) {
	s := &Scheduler{}
	ctx, end := s.beginScanProgress(t.Context(), "task")
	defer end()
	reportScanDone(ctx, true)
	reportScanDone(ctx, false)
	before := s.scanProgressSnapshot()["task"]
	local := map[string]LocalEntry{"file": {EntryType: EntryFile}}
	remote := map[string]RemoteEntry{"folder": {EntryType: EntryDir}, "folder/new": {EntryType: EntryFile}}
	refreshSnapshotCounts(ctx, local, remote)
	local["file"] = LocalEntry{EntryType: EntryFile, Size: 99}
	remote["file"] = RemoteEntry{EntryType: EntryFile}
	refreshSnapshotCounts(ctx, local, remote)
	got := s.scanProgressSnapshot()["task"]
	if got.Local.Files != 1 || got.Remote.Files != 2 || got.Remote.Dirs != 2 ||
		got.Local.FinishedAt != before.Local.FinishedAt || got.Remote.FinishedAt != before.Remote.FinishedAt {
		t.Fatalf("overwrite or upload: %+v", got)
	}
	delete(remote, "folder/new")
	delete(remote, "folder")
	delete(local, "file")
	refreshSnapshotCounts(ctx, local, remote)
	got = s.scanProgressSnapshot()["task"]
	if got.Local.Files != 0 || got.Remote.Files != 1 || got.Remote.Dirs != 1 {
		t.Fatalf("delete: %+v", got)
	}
}
