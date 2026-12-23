package pan115

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
)

const (
	treeFileSplitThreshold = 100_000
	treeStatisticsTimeout  = 3 * time.Second
)

var errTreeStatisticsTimeout = errors.New("115 子树文件数统计超时")

type scanKey struct {
	client *Client
	path   string
}
type scanDir struct {
	entry      Entry
	children   []Entry
	ready      bool
	directOnly bool
}

func childPath(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "/" + name
}

// List the task root normally (drive root has no pickcode). Expand each
// selected subtree only when BFS actually visits it. Never persist snapshots.
func (c *Client) scanEntries(ctx context.Context, scan *sync.Map, path string) ([]Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := scanKey{c, path}
	v, known := scan.Load(key)
	root := Entry{FID: c.rootFolderID, IsDir: true}
	if known {
		d := v.(scanDir)
		if d.ready {
			return d.children, nil
		}
		root = d.entry
		if d.directOnly {
			return c.scanDirect(ctx, scan, path, root.FID, nil, true)
		}
	} else if path != "" {
		e, err := c.statEntryWithAncestors(provider.WithFreshMetadata(ctx), path, true)
		if err != nil {
			return nil, err
		}
		if !e.IsDir {
			return nil, ErrInconsistentListing
		}
		root = e
	}
	var first []Entry
	if root.PickCode == "" || root.FID == "0" {
		entries, err := c.listDirRaw(ctx, root.FID)
		if err != nil {
			return nil, err
		}
		dirs := 0
		for _, e := range entries {
			if e.IsDir {
				dirs++
			}
		}
		wide := dirs >= 16
		if wide && root.FID != "0" {
			var info struct {
				Data []struct {
					CID  flexString `json:"cid"`
					Pick string     `json:"pc"`
					FID  flexString `json:"fid"`
				} `json:"data"`
			}
			if err := c.scanRequest(ctx, cookieWebAPI+"/files/get_info", url.Values{"file_id": {root.FID}}, &info); err != nil {
				if canFallbackTreeScan(ctx, err) {
					return c.scanDirect(ctx, scan, path, root.FID, entries, true)
				}
				return nil, err
			}
			if len(info.Data) == 1 && string(info.Data[0].CID) == root.FID && info.Data[0].FID == "" {
				root.PickCode = info.Data[0].Pick
			}
		}
		if root.PickCode != "" && root.FID != "0" {
			first = entries
		} else {
			if entries == nil {
				entries = []Entry{}
			}
			return c.scanDirect(ctx, scan, path, root.FID, entries, false)
		}
	}
	// Use the first recursive page as the count probe and reuse it for
	// small subtrees. Split large or slow-to-count trees at directory boundaries.
	firstPage, err := c.readCookiePageWithTimeout(ctx, root.FID, int64(c.pageSize), 0, true, treeStatisticsTimeout)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if errors.Is(err, errTreeStatisticsTimeout) {
		return c.scanDirect(ctx, scan, path, root.FID, first, false)
	}
	if err != nil {
		return c.recoverTreeScan(ctx, scan, path, root.FID, err)
	}
	if firstPage.Count > treeFileSplitThreshold {
		return c.scanDirect(ctx, scan, path, root.FID, first, false)
	}
	tree, err := c.cookieTree(ctx, root, firstPage)
	if err == nil {
		err = publishCookieTree(scan, c, path, root.FID, first, tree)
	}
	if err != nil {
		return c.recoverTreeScan(ctx, scan, path, root.FID, err)
	}
	return tree[root.FID], nil
}

func canFallbackTreeScan(ctx context.Context, err error) bool {
	err = mapError(err)
	if ctx.Err() != nil || errors.Is(err, context.Canceled) ||
		errors.Is(err, provider.ErrRecoveryRequired) || errors.Is(err, provider.ErrAuthExpired) ||
		errors.Is(err, provider.ErrPermissionDenied) || errors.Is(err, provider.ErrRateLimited) {
		return false
	}
	var api *apiError
	var network net.Error
	return errors.Is(err, ErrInconsistentListing) || errors.Is(err, provider.ErrNotFound) ||
		errors.Is(err, provider.ErrUnsupported) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) ||
		(errors.As(err, &network) && network.Timeout()) ||
		(errors.As(err, &api) && (api.HTTPStatus >= 500 && api.HTTPStatus <= 504))
}

func (c *Client) recoverTreeScan(ctx context.Context, scan *sync.Map, path, cid string, cause error) ([]Entry, error) {
	cause = mapError(cause)
	if !canFallbackTreeScan(ctx, cause) {
		return nil, fmt.Errorf("115 批量扫描 %s: %w", cid, cause)
	}
	provider.ReportListingWait(ctx, "批量读取未完成，改为逐目录读取", time.Time{})
	entries, err := c.scanDirect(ctx, scan, path, cid, nil, true)
	if err != nil {
		// A failed alternate listing must never be interpreted as an empty or
		// missing task root by the engine.
		if errors.Is(mapError(err), provider.ErrNotFound) {
			err = fmt.Errorf("%w: 逐目录复查未找到 CID %s", ErrInconsistentListing, cid)
		}
		return nil, fmt.Errorf("115 批量扫描 %s 失败（%v），逐目录读取也失败: %w", cid, cause, err)
	}
	return entries, nil
}

func (c *Client) scanDirect(ctx context.Context, scan *sync.Map, path, cid string, entries []Entry, directOnly bool) ([]Entry, error) {
	if entries == nil {
		var err error
		entries, err = c.listDirRaw(ctx, cid)
		if err != nil {
			return nil, err
		}
	}
	counts := scanNameCounts(entries)
	for _, entry := range entries {
		if entry.IsDir && counts[entry.Name] == 1 {
			scan.LoadOrStore(scanKey{c, childPath(path, entry.Name)}, scanDir{entry: entry, directOnly: directOnly})
		}
	}
	return entries, nil
}

func publishCookieTree(scan *sync.Map, c *Client, path, rootID string, first []Entry, tree map[string][]Entry) error {
	if first != nil {
		children := tree[rootID]
		if len(first) != len(children) {
			return ErrInconsistentListing
		}
		direct := make(map[string]Entry, len(first))
		for _, e := range first {
			direct[e.FID] = e
		}
		for _, e := range children {
			old, ok := direct[e.FID]
			if !ok || old.Name != e.Name || old.IsDir != e.IsDir || old.Size != e.Size || old.SHA1 != e.SHA1 {
				return ErrInconsistentListing
			}
		}
	}
	// Validate all parent links before publishing any subdirectory.
	paths := map[string]string{rootID: path}
	queue := []string{rootID}
	for i := 0; i < len(queue); i++ {
		id := queue[i]
		parent, visible := paths[id]
		counts := scanNameCounts(tree[id])
		for _, e := range tree[id] {
			if !e.IsDir {
				continue
			}
			queue = append(queue, e.FID)
			// Leave duplicate names in the parent listing so the engine can
			// quarantine the ambiguous path. Never publish either subtree by name.
			if visible && counts[e.Name] == 1 {
				paths[e.FID] = childPath(parent, e.Name)
			}
		}
	}
	if len(queue) != len(tree) {
		return fmt.Errorf("%w: 115 目录链不完整", ErrInconsistentListing)
	}
	for id, p := range paths {
		scan.Store(scanKey{c, p}, scanDir{children: tree[id], ready: true})
	}
	return nil
}

func scanNameCounts(entries []Entry) map[string]int {
	counts := make(map[string]int, len(entries))
	for _, entry := range entries {
		counts[entry.Name]++
	}
	return counts
}

func (c *Client) cookieTree(ctx context.Context, root Entry, firstPage *filesListResp) (map[string][]Entry, error) {
	defined := map[string]bool{root.FID: true}
	tree := map[string][]Entry{root.FID: nil}
	for page := 1; ; page++ {
		var reply struct {
			Data struct {
				Next *flexBool `json:"has_next_page"`
				List []struct {
					ID     flexString `json:"fid"`
					Parent flexString `json:"pid"`
					Name   string     `json:"fn"`
				} `json:"list"`
			} `json:"data"`
		}
		q := url.Values{"pickcode": {root.PickCode}, "page": {strconv.Itoa(page)}, "per_page": {"5000"}}
		if err := c.scanRequest(ctx, cookieWebAPI+"/files/downfolders", q, &reply); err != nil {
			return nil, err
		}
		d := reply.Data
		if d.Next == nil || d.List == nil || (bool(*d.Next) && len(d.List) == 0) {
			return nil, ErrInconsistentListing
		}
		for _, item := range d.List {
			id, parent := string(item.ID), string(item.Parent)
			if id == "" || parent == "" || item.Name == "" || strings.Contains(item.Name, "/") || item.Name == "." || item.Name == ".." {
				return nil, ErrInconsistentListing
			}
			if defined[id] {
				return nil, ErrInconsistentListing
			}
			defined[id] = true
			if _, ok := tree[id]; !ok {
				tree[id] = nil
			}
			tree[parent] = append(tree[parent], Entry{FID: id, ParentFID: parent, IsDir: true, Name: item.Name})
		}
		lastName := ""
		if len(d.List) > 0 {
			lastName = d.List[len(d.List)-1].Name
		}
		directoryCount := len(defined) - 1
		provider.ReportListingProgress(ctx, provider.ListingProgress{Phase: "子树目录", Page: int64(page), LastName: lastName, Dirs: &directoryCount})
		if !bool(*d.Next) {
			break
		}
	}
	if len(defined) != len(tree) {
		return nil, ErrInconsistentListing
	}
	files, err := c.readPages(ctx, root.FID, true, firstPage)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if !defined[f.ParentFID] || defined[f.FID] {
			return nil, ErrInconsistentListing
		}
		tree[f.ParentFID] = append(tree[f.ParentFID], f)
	}
	return tree, nil
}
