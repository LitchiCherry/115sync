package engine

import (
	"context"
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
