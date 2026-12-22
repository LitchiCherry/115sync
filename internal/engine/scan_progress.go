package engine

import (
	"context"
	"sync"
	"time"

	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
)

type ScanSideProgress struct {
	Done      bool                  `json:"done,omitempty"`
	FinishedAt *time.Time           `json:"finished_at,omitempty"`
	UpdatedAt *time.Time            `json:"updated_at,omitempty"`
	Directory string                `json:"directory"`
	File      string                `json:"file"`
	Dirs      int                   `json:"dirs"`
	Files     int                   `json:"files"`
	Page      int64                 `json:"page,omitempty"`
	Phase     string                `json:"phase,omitempty"`
	LastName  string                `json:"last_name,omitempty"`
	Wait      *provider.ListingWait `json:"wait,omitempty"`
	Listing   bool                  `json:"listing"`
}

type TaskScanProgress struct {
	StartedAt time.Time        `json:"started_at"`
	Step      string           `json:"comparison_step,omitempty"`
	Checking  string           `json:"checking_path,omitempty"`
	Verified  int              `json:"verified_files"`
	VerifyTotal int            `json:"verification_total,omitempty"`
	Local     ScanSideProgress `json:"local"`
	Remote    ScanSideProgress `json:"remote"`
}

type scanProgressKey struct{}

type scanProgress struct {
	mu sync.Mutex
	TaskScanProgress
}

func (s *Scheduler) beginScanProgress(ctx context.Context, taskID string) (context.Context, func()) {
	progress := &scanProgress{TaskScanProgress: TaskScanProgress{StartedAt: time.Now()}}
	s.scanProgress.Store(taskID, progress)
	return context.WithValue(ctx, scanProgressKey{}, progress), func() {
		s.scanProgress.CompareAndDelete(taskID, progress)
	}
}

func (s *Scheduler) scanProgressSnapshot() map[string]TaskScanProgress {
	items := make(map[string]TaskScanProgress)
	s.scanProgress.Range(func(key, value any) bool {
		progress := value.(*scanProgress)
		progress.mu.Lock()
		items[key.(string)] = progress.TaskScanProgress
		progress.mu.Unlock()
		return true
	})
	return items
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
	progress.Remote.Directory = dir
	progress.Remote.Listing = listing
	progress.Remote.Wait = nil
	progress.Remote.Page = 0
	progress.Remote.Phase = ""
	progress.Remote.LastName = ""
	progress.Remote.File = ""
	if listing {
		return
	}
	progress.Remote.Dirs++
	for _, entry := range entries {
		if !entry.IsDir {
			progress.Remote.Files++
			progress.Remote.File = entry.RelPath
		}
	}
}

func remoteListingContext(ctx context.Context, dir string) context.Context {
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
	defer progress.mu.Unlock()
	side := &progress.Remote
	if local {
		side = &progress.Local
	}
	if !side.Done {
		now := time.Now()
		side.FinishedAt = &now
	}
	side.Done = true
	side.Listing = false
	side.Wait = nil
}
