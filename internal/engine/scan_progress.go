package engine

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
)

type ScanSideProgress struct {
	Received   bool                  `json:"received,omitempty"`
	DataAt     *time.Time            `json:"data_at,omitempty"`
	Done       bool                  `json:"done,omitempty"`
	FinishedAt *time.Time            `json:"finished_at,omitempty"`
	UpdatedAt  *time.Time            `json:"updated_at,omitempty"`
	Directory  string                `json:"directory"`
	File       string                `json:"file"`
	Dirs       int                   `json:"dirs"`
	Files      int                   `json:"files"`
	Page       int64                 `json:"page,omitempty"`
	Phase      string                `json:"phase,omitempty"`
	LastName   string                `json:"last_name,omitempty"`
	Wait       *provider.ListingWait `json:"wait,omitempty"`
	Listing    bool                  `json:"listing"`
}

type TaskScanProgress struct {
	StartedAt   time.Time        `json:"started_at"`
	Step        string           `json:"comparison_step,omitempty"`
	Checking    string           `json:"checking_path,omitempty"`
	Verified    int              `json:"verified_files"`
	VerifyTotal int              `json:"verification_total,omitempty"`
	Local       ScanSideProgress `json:"local"`
	Remote      ScanSideProgress `json:"remote"`
}

type scanProgressKey struct{}

type listingCounts struct {
	dirs, files int
}

type ScanProgressStore interface {
	SaveTaskScanProgress(context.Context, string, json.RawMessage) error
}

type scanProgress struct {
	persistMu sync.Mutex
	persist func()

	mu sync.Mutex
	TaskScanProgress
	remotePending map[string]listingCounts
	remoteObserved listingCounts
}

func (s *Scheduler) beginScanProgress(ctx context.Context, taskID string) (context.Context, func()) {
	progress := &scanProgress{TaskScanProgress: TaskScanProgress{StartedAt: time.Now()}, remotePending: make(map[string]listingCounts)}
	if store, ok := s.store.(ScanProgressStore); ok {
		progress.persist = func() {
			progress.persistMu.Lock()
			defer progress.persistMu.Unlock()
			progress.mu.Lock()
			raw, err := json.Marshal(progress.TaskScanProgress)
			progress.mu.Unlock()
			if err == nil {
				persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				err = store.SaveTaskScanProgress(persistCtx, taskID, raw)
			}
			if err != nil {
				slog.Warn("could not save scan progress", "task_id", taskID, "error", err)
			}
		}
		progress.persist()
	}
	s.scanProgress.Store(taskID, progress)
	return context.WithValue(ctx, scanProgressKey{}, progress), func() {
		if progress.persist != nil {
			progress.persist()
		}
		s.scanProgress.CompareAndDelete(taskID, progress)
	}
}

func (s *Scheduler) scanProgressSnapshot() map[string]TaskScanProgress {
	items := make(map[string]TaskScanProgress)
	s.scanProgress.Range(func(key, value any) bool {
		progress := value.(*scanProgress)
		progress.mu.Lock()
		snapshot := progress.TaskScanProgress
		for _, counts := range progress.remotePending {
			snapshot.Remote.Dirs += counts.dirs
			snapshot.Remote.Files += counts.files
		}
		if !snapshot.Remote.Done {
			progress.remoteObserved.dirs = max(progress.remoteObserved.dirs, snapshot.Remote.Dirs)
			progress.remoteObserved.files = max(progress.remoteObserved.files, snapshot.Remote.Files)
			snapshot.Remote.Dirs = progress.remoteObserved.dirs
			snapshot.Remote.Files = progress.remoteObserved.files
		}
		items[key.(string)] = snapshot
		progress.mu.Unlock()
		return true
	})
	return items
}

func reportScanStarted(ctx context.Context, local bool) {
	if progress, ok := ctx.Value(scanProgressKey{}).(*scanProgress); ok {
		progress.mu.Lock()
		defer progress.mu.Unlock()
		side := &progress.Remote
		if local {
			side = &progress.Local
		}
		if side.UpdatedAt == nil {
			now := time.Now()
			side.UpdatedAt = &now
		}
	}
}

func reportLocalScanEntry(ctx context.Context, rel string, directory bool) {
	progress, ok := ctx.Value(scanProgressKey{}).(*scanProgress)
	if !ok {
		return
	}
	progress.mu.Lock()
	defer progress.mu.Unlock()
	now := time.Now()
	progress.Local.UpdatedAt = &now
	progress.Local.DataAt = &now
	progress.Local.Received = true
	if directory {
		progress.Local.Dirs++
		progress.Local.Directory = rel
		progress.Local.File = ""
		return
	}
	progress.Local.Files++
	progress.Local.Directory = ParentPath(rel)
	progress.Local.File = rel
}

func reportRemoteListing(ctx context.Context, dir string, entries []provider.RemoteEntry, listing bool) {
	progress, ok := ctx.Value(scanProgressKey{}).(*scanProgress)
	if !ok {
		return
	}
	progress.mu.Lock()
	defer progress.mu.Unlock()
	now := time.Now()
	progress.Remote.UpdatedAt = &now
	progress.Remote.Done = false
	progress.Remote.FinishedAt = nil
	progress.Remote.Directory = dir
	progress.Remote.Listing = listing
	progress.Remote.Wait = nil
	progress.Remote.Page = 0
	progress.Remote.Phase = ""
	progress.Remote.LastName = ""
	progress.Remote.File = ""
	delete(progress.remotePending, dir)
	if listing {
		return
	}
	progress.Remote.Received = true
	progress.Remote.DataAt = &now
	progress.Remote.Dirs++
	for _, entry := range entries {
		if !entry.IsDir {
			progress.Remote.Files++
			progress.Remote.File = entry.RelPath
		}
	}
}

func remoteListingContext(ctx context.Context, dir string) context.Context {
	reportScanStarted(ctx, false)
	progress, ok := ctx.Value(scanProgressKey{}).(*scanProgress)
	if !ok {
		return ctx
	}
	return provider.WithListingProgress(ctx, func(update provider.ListingProgress) {
		progress.mu.Lock()
		defer progress.mu.Unlock()
		now := time.Now()
		progress.Remote.UpdatedAt = &now
		progress.Remote.Done = false
		progress.Remote.Directory = dir
		progress.Remote.Listing = true
		progress.Remote.Wait = update.Wait
		if update.Wait != nil {
			return
		}
		if update.Dirs != nil || update.Files != nil {
			if progress.remotePending == nil {
				progress.remotePending = make(map[string]listingCounts)
			}
			counts := progress.remotePending[dir]
			if update.Dirs != nil {
				counts.dirs = *update.Dirs
			}
			if update.Files != nil {
				counts.files = *update.Files
			}
			progress.remotePending[dir] = counts
			progress.Remote.Received = true
			progress.Remote.DataAt = &now
		}
		progress.Remote.Page = update.Page
		progress.Remote.Phase = update.Phase
		progress.Remote.LastName = update.LastName
		progress.Remote.File = ""
	})
}

func reportVerificationTotal(ctx context.Context, total int) {
	if progress, ok := ctx.Value(scanProgressKey{}).(*scanProgress); ok {
		progress.mu.Lock()
		progress.VerifyTotal = total
		progress.mu.Unlock()
	}
}

func reportComparison(ctx context.Context, step, path string, verified int) {
	progress, ok := ctx.Value(scanProgressKey{}).(*scanProgress)
	if !ok {
		return
	}
	progress.mu.Lock()
	defer progress.mu.Unlock()
	if progress.Step == "" {
		progress.Remote.Wait = nil
		progress.Remote.Listing = false
	}
	progress.Step = step
	progress.Checking = path
	progress.Verified += verified
}

func reportScanDone(ctx context.Context, local bool) {
	progress, ok := ctx.Value(scanProgressKey{}).(*scanProgress)
	if !ok {
		return
	}
	progress.mu.Lock()
	defer func() {
		progress.mu.Unlock()
		if progress.persist != nil {
			progress.persist()
		}
	}()
	side := &progress.Remote
	if local {
		side = &progress.Local
	}
	if !side.Done {
		now := time.Now()
		side.FinishedAt = &now
	}
	side.Received = true
	side.Done = true
	side.Listing = false
	side.Wait = nil
}

// refreshSnapshotCounts counts paths, not actions: overwrites and repeated
// attempts do not add files. Both scanners include the task root in Dirs.
func refreshSnapshotCounts(ctx context.Context, local map[string]LocalEntry, remote map[string]RemoteEntry) {
	progress, ok := ctx.Value(scanProgressKey{}).(*scanProgress)
	if !ok {
		return
	}
	l, r := listingCounts{dirs: 1}, listingCounts{dirs: 1}
	for path, entry := range local {
		if path != "" && !entry.Skipped {
			l.addEntry(entry.EntryType)
		}
	}
	for path, entry := range remote {
		if path != "" && !entry.Skipped {
			r.addEntry(entry.EntryType)
		}
	}

	progress.mu.Lock()
	changed := false
	update := func(side *ScanSideProgress, counts listingCounts) {
		if side.Done && (side.Files != counts.files || side.Dirs != counts.dirs) {
			side.Files, side.Dirs = counts.files, counts.dirs
			changed = true
		}
	}
	if local != nil {
		update(&progress.Local, l)
	}
	if remote != nil {
		clear(progress.remotePending)
		update(&progress.Remote, r)
	}
	progress.mu.Unlock()
	if changed && progress.persist != nil {
		progress.persist()
	}
}

func (counts *listingCounts) addEntry(kind EntryType) {
	switch kind {
	case EntryDir:
		counts.dirs++
	case EntryFile:
		counts.files++
	}
}
