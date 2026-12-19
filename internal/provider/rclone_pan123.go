package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/hash"
)

// Pan123Options carries all settings required to construct a dual-protocol 123Pan backend.
type Pan123Options struct {
	Protocol string // "open_api" (default) or "web"

	// OpenAPI credentials
	ClientID       string
	ClientSecret   string
	AccessToken    string
	TokenExpiresAt time.Time
	UseDirectLink  bool
	DirectLinkKey  string
	DirectLinkTTL  int // minutes

	// Personal Web credentials
	Username string
	Password string
	Platform string

	// Common options
	RootFolderID       string
	UserAgent          string
	HTTPClient         *http.Client
	ProxyURL           string
	InsecureSkipVerify bool
	RateLimitQPS       float64
	Pacer              *AdaptivePacer
	UploadConcurrency  int
	OnTokenUpdate      func(accessToken string, expiresAt time.Time)

	// Optional endpoint overrides (primarily for unit tests).
	OpenAPIBaseURL string
	WebLoginURL    string
	WebAPIURL      string
	WebOrigin      string
}

// Pan123Opener constructs a 123Pan Backend from Pan123Options.
// Registered via RegisterPan123Opener to keep internal/provider decoupled from
// internal/provider/pan123 without circular imports.
type Pan123Opener func(ctx context.Context, opts Pan123Options) (Backend, error)

var (
	pan123OpenerMu sync.RWMutex
	pan123OpenerFn Pan123Opener
)

// RegisterPan123Opener registers the global 123Pan backend constructor used by
// both Factory.Open and the registered rclone "pan123" fs.Fs backend.
func RegisterPan123Opener(opener Pan123Opener) {
	pan123OpenerMu.Lock()
	pan123OpenerFn = opener
	pan123OpenerMu.Unlock()
}

// GetPan123Opener returns the currently registered global Pan123Opener, or nil if unset.
func GetPan123Opener() Pan123Opener {
	pan123OpenerMu.RLock()
	fn := pan123OpenerFn
	pan123OpenerMu.RUnlock()
	return fn
}

type pan123Fs struct {
	name     string
	root     string
	backend  Backend
	features *fs.Features
}

type pan123Object struct {
	fs     *pan123Fs
	remote string
	entry  RemoteEntry
}

var (
	_ fs.Fs         = (*pan123Fs)(nil)
	_ fs.Mover      = (*pan123Fs)(nil)
	_ fs.DirMover   = (*pan123Fs)(nil)
	_ fs.Shutdowner = (*pan123Fs)(nil)
	_ fs.Object     = (*pan123Object)(nil)
	_ fs.IDer       = (*pan123Object)(nil)
)

func (f *pan123Fs) Name() string {
	return f.name
}

func (f *pan123Fs) Root() string {
	return f.root
}

func (f *pan123Fs) String() string {
	return fmt.Sprintf("pan123:%s", f.root)
}

func (f *pan123Fs) Precision() time.Duration {
	return fs.ModTimeNotSupported
}

func (f *pan123Fs) Hashes() hash.Set {
	return hash.NewHashSet(hash.MD5)
}

func (f *pan123Fs) Features() *fs.Features {
	return f.features
}

func (f *pan123Fs) fullPath(rel string) string {
	norm := normalizeRemotePath(rel)
	if f.root == "" {
		return norm
	}
	if norm == "" {
		return f.root
	}
	return f.root + "/" + norm
}

func (f *pan123Fs) stripRoot(rel string) string {
	norm := normalizeRemotePath(rel)
	if f.root == "" {
		return norm
	}
	return strings.TrimPrefix(norm, f.root+"/")
}

// BatchDeleteLimit/IfUnchanged expose the native backend's multi-ID deletion
// capability through the rclone fs wrapper.
func (f *pan123Fs) BatchDeleteLimit() int {
	if bd, ok := f.backend.(BatchDeleter); ok {
		return bd.BatchDeleteLimit()
	}
	return 0
}

func (f *pan123Fs) BatchDeleteIfUnchanged(ctx context.Context, reqs []BatchDeleteRequest) []error {
	bd, ok := f.backend.(BatchDeleter)
	if !ok {
		errs := make([]error, len(reqs))
		for i := range errs {
			errs[i] = ErrUnsupported
		}
		return errs
	}
	scoped := make([]BatchDeleteRequest, len(reqs))
	for i, req := range reqs {
		scoped[i] = BatchDeleteRequest{Path: f.fullPath(req.Path), Expected: req.Expected}
	}
	return bd.BatchDeleteIfUnchanged(ctx, scoped)
}

// BatchMoveLimit/IfUnchanged expose the native backend's multi-ID move
// capability through the rclone fs wrapper.
func (f *pan123Fs) BatchMoveLimit() int {
	if bm, ok := f.backend.(BatchMover); ok {
		return bm.BatchMoveLimit()
	}
	return 0
}

func (f *pan123Fs) BatchMoveIfUnchanged(ctx context.Context, reqs []BatchMoveRequest) []BatchMoveResult {
	bm, ok := f.backend.(BatchMover)
	if !ok {
		out := make([]BatchMoveResult, len(reqs))
		for i := range out {
			out[i].Err = ErrUnsupported
		}
		return out
	}
	scoped := make([]BatchMoveRequest, len(reqs))
	for i, req := range reqs {
		scoped[i] = BatchMoveRequest{Src: f.fullPath(req.Src), Dst: f.fullPath(req.Dst), Expected: req.Expected}
	}
	out := bm.BatchMoveIfUnchanged(ctx, scoped)
	for i := range out {
		if out[i].Err == nil {
			out[i].Entry.RelPath = f.stripRoot(out[i].Entry.RelPath)
		}
	}
	return out
}

func (f *pan123Fs) List(ctx context.Context, dir string) (fs.DirEntries, error) {
	dirNorm := normalizeRemotePath(dir)
	entries, err := f.backend.List(ctx, f.fullPath(dirNorm))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fs.ErrorDirNotFound
		}
		return nil, err
	}

	out := make(fs.DirEntries, 0, len(entries))
	for _, e := range entries {
		rel := e.Name
		if dirNorm != "" {
			rel = dirNorm + "/" + e.Name
		}
		if e.IsDir {
			d := fs.NewDir(rel, e.ModTime)
			if e.RemoteID != "" {
				d.SetID(e.RemoteID)
			}
			if e.ParentID != "" {
				d.SetParentID(e.ParentID)
			}
			out = append(out, d)
		} else {
			out = append(out, &pan123Object{
				fs:     f,
				remote: rel,
				entry:  e,
			})
		}
	}
	return out, nil
}

func (f *pan123Fs) NewObject(ctx context.Context, remote string) (fs.Object, error) {
	rel := normalizeRemotePath(remote)
	if rel == "" {
		return nil, fs.ErrorIsDir
	}
	entry, err := f.backend.Stat(ctx, f.fullPath(rel))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fs.ErrorObjectNotFound
		}
		return nil, err
	}
	if entry.IsDir {
		return nil, fs.ErrorIsDir
	}
	return &pan123Object{
		fs:     f,
		remote: rel,
		entry:  entry,
	}, nil
}

func (f *pan123Fs) Put(ctx context.Context, in io.Reader, src fs.ObjectInfo, options ...fs.OpenOption) (fs.Object, error) {
	rel := normalizeRemotePath(src.Remote())
	if rel == "" {
		return nil, errors.New("pan123 put requires non-empty remote path")
	}
	target := f.fullPath(rel)
	entry, err := f.backend.Put(ctx, target, in, src.Size(), src.ModTime(ctx))
	if err != nil {
		return nil, err
	}
	return &pan123Object{
		fs:     f,
		remote: rel,
		entry:  entry,
	}, nil
}

func (f *pan123Fs) Mkdir(ctx context.Context, dir string) error {
	target := f.fullPath(dir)
	if target == "" {
		return nil
	}
	_, err := f.backend.Mkdir(ctx, target)
	return err
}

func (f *pan123Fs) Rmdir(ctx context.Context, dir string) error {
	target := f.fullPath(dir)
	if target == "" {
		return nil
	}
	ctx = WithFreshMetadata(ctx)
	entry, err := f.backend.Stat(ctx, target)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return fs.ErrorDirNotFound
		}
		return err
	}
	if !entry.IsDir {
		return fs.ErrorDirNotFound
	}
	entries, err := f.backend.List(ctx, target)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return fs.ErrorDirectoryNotEmpty
	}
	if err := DeleteIfUnchanged(ctx, f.backend, target, entry); err != nil {
		if errors.Is(err, ErrNotFound) {
			return fs.ErrorDirNotFound
		}
		return err
	}
	return nil
}

func (f *pan123Fs) Move(ctx context.Context, src fs.Object, remote string) (fs.Object, error) {
	srcObj, ok := src.(*pan123Object)
	if !ok || srcObj.fs.backend != f.backend {
		return nil, fs.ErrorCantMove
	}
	dstRel := normalizeRemotePath(remote)
	if dstRel == "" {
		return nil, fs.ErrorCantMove
	}
	srcFull := srcObj.fs.fullPath(srcObj.remote)
	dstFull := f.fullPath(dstRel)
	if err := MoveIfUnchanged(WithFreshMetadata(ctx), f.backend, srcFull, dstFull, srcObj.entry); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fs.ErrorObjectNotFound
		}
		return nil, err
	}
	updated := srcObj.entry
	updated.RelPath = dstFull
	updated.Name = path.Base(dstRel)
	return &pan123Object{
		fs:     f,
		remote: dstRel,
		entry:  updated,
	}, nil
}

func (f *pan123Fs) DirMove(ctx context.Context, src fs.Fs, srcRemote, dstRemote string) error {
	srcFs, ok := src.(*pan123Fs)
	if !ok || srcFs.backend != f.backend {
		return fs.ErrorCantDirMove
	}
	srcFull := srcFs.fullPath(srcRemote)
	dstFull := f.fullPath(dstRemote)
	if srcFull == "" || dstFull == "" {
		return fs.ErrorCantDirMove
	}
	ctx = WithFreshMetadata(ctx)
	srcEntry, err := f.backend.Stat(ctx, srcFull)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return fs.ErrorDirNotFound
		}
		return err
	}
	if !srcEntry.IsDir {
		return fs.ErrorIsFile
	}
	if _, err := f.backend.Stat(ctx, dstFull); err == nil {
		return fs.ErrorDirExists
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	if err := MoveIfUnchanged(ctx, f.backend, srcFull, dstFull, srcEntry); err != nil {
		if errors.Is(err, ErrNotFound) {
			return fs.ErrorDirNotFound
		}
		return err
	}
	return nil
}

func (f *pan123Fs) Shutdown(ctx context.Context) error {
	if f.backend != nil {
		return f.backend.Close()
	}
	return nil
}

// pan123Object methods

func (o *pan123Object) Fs() fs.Info {
	return o.fs
}

func (o *pan123Object) String() string {
	return o.remote
}

func (o *pan123Object) Remote() string {
	return o.remote
}

func (o *pan123Object) ModTime(ctx context.Context) time.Time {
	return o.entry.ModTime
}

func (o *pan123Object) Size() int64 {
	return o.entry.Size
}

func (o *pan123Object) ID() string {
	return o.entry.RemoteID
}

func (o *pan123Object) Storable() bool {
	return true
}

func (o *pan123Object) Hash(ctx context.Context, ty hash.Type) (string, error) {
	switch ty {
	case hash.MD5:
		if o.entry.HashAlgo == HashMD5 {
			return o.entry.Hash, nil
		}
		return "", nil
	default:
		return "", hash.ErrUnsupported
	}
}

func (o *pan123Object) SetModTime(ctx context.Context, t time.Time) error {
	return fs.ErrorCantSetModTime
}

func (o *pan123Object) Open(ctx context.Context, options ...fs.OpenOption) (io.ReadCloser, error) {
	var offset int64
	var limit int64 = -1

	for _, opt := range options {
		switch x := opt.(type) {
		case *fs.RangeOption:
			offset, limit = x.Decode(o.Size())
		case *fs.SeekOption:
			offset = x.Offset
		}
	}
	if offset < 0 {
		offset = 0
	}

	rc, err := o.fs.backend.Open(ctx, o.fs.fullPath(o.remote), offset)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fs.ErrorObjectNotFound
		}
		return nil, err
	}
	if limit >= 0 {
		return &limitedReadCloser{
			Reader: io.LimitReader(rc, limit),
			Closer: rc,
		}, nil
	}
	return rc, nil
}

func (o *pan123Object) Update(ctx context.Context, in io.Reader, src fs.ObjectInfo, options ...fs.OpenOption) error {
	entry, err := o.fs.backend.Put(ctx, o.fs.fullPath(o.remote), in, src.Size(), src.ModTime(ctx))
	if err != nil {
		return err
	}
	o.entry = entry
	return nil
}

func (o *pan123Object) Remove(ctx context.Context) error {
	err := DeleteIfUnchanged(WithFreshMetadata(ctx), o.fs.backend, o.fs.fullPath(o.remote), o.entry)
	if errors.Is(err, ErrNotFound) {
		return fs.ErrorObjectNotFound
	}
	return err
}
