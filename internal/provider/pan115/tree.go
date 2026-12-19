package pan115

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
)

type scanKey struct {
	client *Client
	path   string
}
type scanDir struct {
	entry    Entry
	children []Entry
	ready    bool
	direct   bool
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
		if d.direct {
			root.PickCode = ""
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
				return nil, err
			}
			if len(info.Data) == 1 && string(info.Data[0].CID) == root.FID && info.Data[0].FID == "" {
				root.PickCode = info.Data[0].Pick
			}
		}
		if root.PickCode != "" && root.FID != "0" {
			first = entries
		} else {
			for _, e := range entries {
				if e.IsDir {
					k := scanKey{c, childPath(path, e.Name)}
					if _, dup := scan.LoadOrStore(k, scanDir{entry: e, direct: wide}); dup {
						return nil, ErrInconsistentListing
					}
				}
			}
			return entries, nil
		}
	}
	tree, err := c.cookieTree(ctx, root)
	if errors.Is(err, provider.ErrNotFound) {
		return nil, ErrInconsistentListing
	}
	if err != nil {
		return nil, fmt.Errorf("115 批量扫描 %s: %w", root.FID, err)
	}
	if first != nil {
		children := tree[root.FID]
		if len(first) != len(children) {
			return nil, ErrInconsistentListing
		}
		direct := make(map[string]Entry, len(first))
		for _, e := range first {
			direct[e.FID] = e
		}
		for _, e := range children {
			old, ok := direct[e.FID]
			if !ok || old.Name != e.Name || old.IsDir != e.IsDir || old.Size != e.Size || old.SHA1 != e.SHA1 {
				return nil, ErrInconsistentListing
			}
		}
	}
	// Validate all parent links before publishing any subdirectory.
	paths := map[string]string{root.FID: path}
	queue := []string{root.FID}
	names := map[string]bool{path: true}
	for i := 0; i < len(queue); i++ {
		id := queue[i]
		for _, e := range tree[id] {
			if !e.IsDir {
				continue
			}
			p := childPath(paths[id], e.Name)
			if names[p] {
				return nil, ErrInconsistentListing
			}
			names[p] = true
			paths[e.FID] = p
			queue = append(queue, e.FID)
		}
	}
	if len(paths) != len(tree) {
		return nil, fmt.Errorf("%w: 115 目录链不完整", ErrInconsistentListing)
	}
	for id, p := range paths {
		scan.Store(scanKey{c, p}, scanDir{children: tree[id], ready: true})
	}
	return tree[root.FID], nil
}

func (c *Client) cookieTree(ctx context.Context, root Entry) (map[string][]Entry, error) {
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
		if !bool(*d.Next) {
			break
		}
	}
	if len(defined) != len(tree) {
		return nil, ErrInconsistentListing
	}
	files, err := c.readPages(ctx, root.FID, true)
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
