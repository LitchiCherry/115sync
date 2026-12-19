package engine

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
)

// Resolve event IDs only against the task's own committed tree. Never accept
// event paths as input to file operations, even on a shared account.
func lifeParents(existing map[string]RemoteEntry, changes []provider.Life115Change) ([]string, bool) {
	if len(changes) == 0 {
		return nil, true
	}
	ids := make(map[string]string, len(existing))
	parents := map[string]string{}
	for p, e := range existing {
		if e.RemoteID != "" {
			if _, dup := ids[e.RemoteID]; dup {
				return nil, false
			}
			ids[e.RemoteID] = p
			if e.EntryType == EntryDir {
				parents[e.RemoteID] = p
			}
		}
		if ParentPath(p) == "" && e.RemoteParentID != "" {
			parents[e.RemoteParentID] = ""
		}
	}
	dirty := map[string]bool{}
	for _, change := range changes {
		old, known := ids[change.ID]
		if known {
			if existing[old].EntryType == EntryDir {
				return nil, false
			}
			dirty[ParentPath(old)] = true
		}
		if change.Kind == 22 {
			if !known {
				return nil, false
			}
			continue
		}
		dir, ok := parents[change.Parent]
		if !ok {
			return nil, false
		}
		dirty[dir] = true
	}
	if len(dirty) > maxPartialWatchDirs {
		return nil, false
	}
	result := make([]string, 0, len(dirty))
	for p := range dirty {
		result = append(result, p)
	}
	slices.Sort(result)
	return result, true
}

func lifeScan(ctx context.Context, src provider.Life115Source, b provider.Backend, ignore *IgnoreMatcher, existing map[string]RemoteEntry, cursor string, allowMissing bool, baseline map[string]BaselineEntry, filter FileSizeFilter, nfc, recoverSwaps bool) (map[string]RemoteEntry, string, bool, []PathIssue, error) {
	listingCtx := remoteListingContext(ctx, "")
	provider.ReportListingWait(listingCtx, "正在读取 115 操作事件", time.Time{})
	changes, next, full, err := src.Life115(listingCtx, cursor)
	if err == nil {
		provider.ReportListingProgress(listingCtx, provider.ListingProgress{})
	}
	if err != nil {
		return nil, cursor, false, nil, err
	}
	if !full && cursor != "" && next != "" {
		if dirs, ok := lifeParents(existing, changes); ok {
			if len(dirs) == 0 {
				return filterRemoteIgnored(applyRemoteSizeLimit(existing, filter), ignore), next, false, nil, nil
			}
			snap, issues, err := scanRemotePartialDirsWithIssues(provider.WithFreshMetadata(ctx), b, b.Capabilities(), ignore, existing, dirs, baseline, filter, nfc, recoverSwaps)
			if err != nil {
				return nil, cursor, false, issues, err
			}
			// A one-level listing cannot prove a new directory's descendants, or
			// distinguish a missing subtree from a rename. Reconcile before pruning.
			reconcile := false
			for p, e := range snap {
				if e.EntryType == EntryDir {
					prev, found := existing[p]
					if !found || prev.EntryType != EntryDir || prev.RemoteID != e.RemoteID {
						reconcile = true
						break
					}
				}
			}
			for p, e := range existing {
				if e.EntryType == EntryDir && snap[p].EntryType != EntryDir {
					reconcile = true
					break
				}
			}
			if !reconcile {
				return snap, next, false, issues, nil
			}
		}
	}
	snap, issues, err := scanRemoteFullBFS(provider.WithFreshMetadata(ctx), b, b.Capabilities(), ignore, allowMissing, baseline, filter, nfc, existing, false, false, recoverSwaps)
	if err != nil {
		return nil, cursor, false, issues, err
	}
	return snap, next, true, issues, nil
}

// Re-read each affected parent once. For a removed subtree, check the
// highest absent ancestor whose parent is still present in the new snapshot.
func confirm115Deletes(ctx context.Context, b provider.Backend, actions []Action, snap map[string]RemoteEntry, nfc bool) error {
	check := map[string]map[string]bool{}
	for _, a := range actions {
		if a.Type != ActionDeleteLocal && a.Type != ActionTrashLocal {
			continue
		}
		p := a.RelPath
		if p == "" {
			return provider.ErrRemoteChanged
		}
		for ParentPath(p) != "" && snap[ParentPath(p)].EntryType != EntryDir {
			p = ParentPath(p)
		}
		dir := ParentPath(p)
		if check[dir] == nil {
			check[dir] = map[string]bool{}
		}
		check[dir][p] = true
	}
	for dir, missing := range check {
		raw := ""
		if dir != "" {
			raw = snap[dir].ActualPath()
		}
		reportComparison(ctx, "复核云端删除目录", raw, 0)
		items, err := b.List(provider.WithFreshMetadata(ctx), raw)
		if err != nil {
			return fmt.Errorf("115 删除复核失败: %w", err)
		}
		items, err = normalizeListedItems(raw, items, b.Capabilities(), false)
		if err != nil {
			return err
		}
		for _, item := range items {
			if missing[NormalizeRelPathNFC(item.RelPath, nfc)] {
				return fmt.Errorf("%w: 115 删除复核发现路径仍存在 %s", provider.ErrRemoteChanged, item.RelPath)
			}
		}
	}
	return nil
}
