package api

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/chenbin3625/OpenSync-fnOS/internal/engine"
	"github.com/chenbin3625/OpenSync-fnOS/internal/fnos"
	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
	"github.com/chenbin3625/OpenSync-fnOS/internal/store"
)

var errInvalidConflictPath = errors.New("invalid or unsafe conflict path")
var errConflictVersionChanged = errors.New("冲突文件版本已变化")
var errConflictModeForbidden = errors.New("当前同步模式不允许该冲突处理动作")

// RegisterP1Routes wires P1 task action history and OAuth web callback routes onto mux.
func (s *Server) RegisterP1Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/tasks/{id}/actions", s.handleListTaskActions)
}

func (s *Server) handleListTaskActions(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	actions, err := s.store.ListTaskActions(r.Context(), id, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "ACTIONS_LIST_FAILED", err.Error())
		return
	}
	writeData(w, http.StatusOK, actions)
}

func (s *Server) resolveConflictFiles(ctx context.Context, c store.ConflictRecord, action string) (bool, error) {
	runtime, err := s.store.GetTaskRuntime(ctx, c.TaskID)
	if err != nil {
		return false, fmt.Errorf("load task %s: %w", c.TaskID, err)
	}
	task := runtime.Task
	current, err := s.store.GetConflict(ctx, c.ID)
	if err != nil {
		return false, fmt.Errorf("reload conflict %s: %w", c.ID, err)
	}
	if current.TaskID != c.TaskID || current.Status != "resolving" {
		return false, fmt.Errorf("此冲突记录已关闭或已失效: %w", errInvalidConflictPath)
	}

	validRoot, err := s.fnosMgr.ValidatePath(task.LocalPath)
	if err != nil {
		return false, fmt.Errorf("validate task local path: %w", err)
	}
	localRoot, err := os.OpenRoot(validRoot)
	if err != nil {
		return false, fmt.Errorf("open task local root: %w", err)
	}
	defer localRoot.Close()
	revalidatedRoot, err := s.fnosMgr.ValidatePath(validRoot)
	if err != nil || filepath.Clean(revalidatedRoot) != filepath.Clean(validRoot) {
		if err == nil {
			err = fnos.ErrPathNotAuthorized
		}
		return false, fmt.Errorf("revalidate task local root: %w", err)
	}
	rootInfo, err := localRoot.Stat(".")
	if err != nil {
		return false, err
	}
	currentRootInfo, err := os.Lstat(validRoot)
	if err != nil || !os.SameFile(rootInfo, currentRootInfo) {
		return false, fmt.Errorf("%w: 本地同步根目录已更换", errConflictVersionChanged)
	}
	if err := s.reconcileTaskLocalRoot(ctx, runtime, localRoot); err != nil {
		if errors.Is(err, engine.ErrLocalRootReplaced) {
			return false, fmt.Errorf("%w: 本地同步根目录已更换", errConflictVersionChanged)
		}
		return false, err
	}
	// The rebind may have rewritten the stored device numbers of this conflict.
	if current, err = s.store.GetConflict(ctx, c.ID); err != nil {
		return false, fmt.Errorf("reload conflict %s: %w", c.ID, err)
	}

	relClean, _, err := resolveSafePathWithinRoot(validRoot, current.RelPath)
	if err != nil {
		return false, fmt.Errorf("rel_path %q: %w", current.RelPath, err)
	}
	copyClean, _, err := resolveSafePathWithinRoot(validRoot, current.ConflictCopyPath)
	if err != nil {
		return false, fmt.Errorf("conflict_copy_path %q: %w", current.ConflictCopyPath, err)
	}
	downloadWinner := copyClean == "" && action == "keep_remote" && current.ResolutionApplied == "skipped"
	mode := engine.SyncMode(task.Mode)
	isUploadMode := mode == engine.ModeUploadOnly || mode == engine.ModeMirrorUpload
	if isUploadMode && (action != "keep_local" || copyClean != "") {
		return false, fmt.Errorf("%w: 上传模式不允许修改或删除本地文件", errConflictModeForbidden)
	}
	if mode.IsDownload() && action == "keep_local" {
		return false, fmt.Errorf("%w: 下载模式不允许修改远端文件", errConflictModeForbidden)
	}
	if copyClean == "" && action != "keep_local" && !downloadWinner {
		return false, nil
	}
	if relClean == "" || relClean == copyClean {
		return false, fmt.Errorf("invalid main or copy path: %w", errInvalidConflictPath)
	}

	var versions struct {
		Copy   *store.TreeBaselineRow `json:"copy"`
		Main   *store.TreeBaselineRow `json:"main"`
		Winner *store.TreeBaselineRow `json:"winner"`
	}
	if err := json.Unmarshal([]byte(current.FileVersionsJSON), &versions); err != nil {
		return false, fmt.Errorf("decode conflict versions: %w", err)
	}
	if versions.Winner != nil && action != "keep_local" {
		return false, fmt.Errorf("%w: 请继续完成已发布的本地版本", errConflictVersionChanged)
	}

	opCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	rem, backend, err := s.openTaskBackend(opCtx, task)
	if err != nil {
		return false, fmt.Errorf("open remote backend: %w", err)
	}
	defer backend.Close()
	transformed := rem.CryptEnabled || task.CompressionEnabled

	commitBaseline := func(upserts []store.TreeBaselineRow, deletes []string) error {
		commitCtx, cancelCommit := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancelCommit()
		return s.store.BatchUpdateBaseline(commitCtx, task.ID, upserts, deletes)
	}
	clearCursor := func() error {
		return s.store.UpdateTaskCursor(opCtx, task.ID, "")
	}

	relLocalActual, relRemoteActual := s.resolveTaskActualPaths(opCtx, task, relClean)
	copyLocalActual, copyRemoteActual := relClean, relClean
	if copyClean != "" {
		copyLocalActual, copyRemoteActual = s.resolveTaskActualPaths(opCtx, task, copyClean)
	}

	if downloadWinner {
		var local, remote engine.EntrySnapshot
		if json.Unmarshal([]byte(current.LocalMetaJSON), &local) != nil ||
			json.Unmarshal([]byte(current.RemoteMetaJSON), &remote) != nil ||
			!remote.Present || remote.EntryType != engine.EntryFile || (local.Present && local.EntryType != engine.EntryFile) {
			return false, fmt.Errorf("%w: 无法从当前云端文件恢复 %q", errConflictVersionChanged, relClean)
		}
		if s.scheduler == nil {
			return false, errors.New("同步调度器不可用")
		}
		if err := clearCursor(); err != nil {
			return false, err
		}
		winner, err := s.scheduler.DownloadConflictWinner(opCtx, task.ID, localRoot, backend, relClean, relLocalActual, relRemoteActual, local, remote)
		if errors.Is(err, engine.ErrConflictLocalChanged) {
			return false, fmt.Errorf("%w: %q", errConflictVersionChanged, relClean)
		}
		if err != nil {
			return false, err
		}
		return false, commitBaseline([]store.TreeBaselineRow{toStoreBaselineRow(task.ID, winner)}, nil)
	}

	if copyClean == "" {
		// A skipped conflict has no generated copy. Read the main path's observed version.
		fi, err := localRoot.Lstat(filepath.FromSlash(relLocalActual))
		if err != nil {
			return false, err
		}
		var local, remote engine.EntrySnapshot
		localValid := json.Unmarshal([]byte(current.LocalMetaJSON), &local) == nil
		remoteValid := json.Unmarshal([]byte(current.RemoteMetaJSON), &remote) == nil
		if fi.IsDir() {
			if !localValid || !remoteValid {
				return false, fmt.Errorf("%w: %q", errConflictVersionChanged, relClean)
			}
			if local.Present {
				if local.EntryType != engine.EntryDir || !engine.MatchesLocalVersion(engine.LocalEntry{
					EntryType: local.EntryType, Size: local.Size, ModTimeNs: local.ModTimeNs,
					Dev: local.Dev, Ino: local.Ino, ChangeTimeNs: local.ChangeTimeNs,
				}, fi) {
					return false, fmt.Errorf("%w: %q", errConflictVersionChanged, relClean)
				}
			}
			if remote.Present {
				observed := conflictRemoteVersion(store.TreeBaselineRow{
					EntryType: string(remote.EntryType), RemoteID: remote.RemoteID, RemoteSize: remote.Size,
					RemoteModTimeNs: remote.ModTimeNs, RemoteHashAlgo: remote.HashAlgo, RemoteHash: remote.Hash, RemoteETag: remote.ETag,
				})
				if err := provider.CheckRemoteVersion(opCtx, backend, relRemoteActual, &observed); err != nil {
					return false, err
				}
			}
			if err := clearCursor(); err != nil {
				return false, err
			}
			if _, err := backend.Mkdir(opCtx, relRemoteActual); err != nil {
				return false, fmt.Errorf("mkdir remote %q: %w", relClean, err)
			}
			return true, nil
		}
		if !localValid || !remoteValid ||
			!local.Present || !engine.MatchesLocalVersion(engine.LocalEntry{
			EntryType: local.EntryType, Size: local.Size, ModTimeNs: local.ModTimeNs,
			Dev: local.Dev, Ino: local.Ino, ChangeTimeNs: local.ChangeTimeNs,
		}, fi) {
			return false, fmt.Errorf("%w: %q", errConflictVersionChanged, relClean)
		}
		var expected *provider.RemoteEntry
		if remote.Present {
			observed := conflictRemoteVersion(store.TreeBaselineRow{
				EntryType: string(remote.EntryType), RemoteID: remote.RemoteID, RemoteSize: remote.Size,
				RemoteModTimeNs: remote.ModTimeNs, RemoteHashAlgo: remote.HashAlgo, RemoteHash: remote.Hash, RemoteETag: remote.ETag,
			})
			expected = &observed
		}
		if err := provider.CheckRemoteVersion(opCtx, backend, relRemoteActual, expected); err != nil {
			return false, err
		}
		if err := clearCursor(); err != nil {
			return false, err
		}
		winner, err := uploadLocalConflictWinner(opCtx, localRoot, backend, transformed, task.ID, relLocalActual, relRemoteActual, fi)
		if err != nil {
			return false, err
		}
		winner.RelPath = relClean
		winner.ParentPath = engine.ParentPath(relClean)
		return false, commitBaseline([]store.TreeBaselineRow{winner}, nil)
	}

	copyInfo, err := conflictLocalFile(localRoot, copyLocalActual, versions.Copy)
	if err != nil {
		return false, err
	}
	remoteCopy, err := backend.Stat(provider.WithFreshMetadata(opCtx), copyRemoteActual)
	if err != nil && !errors.Is(err, provider.ErrNotFound) {
		return false, fmt.Errorf("inspect remote conflict copy %q: %w", copyClean, err)
	}
	remoteCopyExists := err == nil
	if mode.IsDownload() && remoteCopyExists {
		return false, fmt.Errorf("%w: 下载模式不允许删除远端冲突副本 %q", errConflictModeForbidden, copyClean)
	}
	if remoteCopyExists && (versions.Copy == nil || remoteCopy.IsDir ||
		!provider.MatchesRemoteVersion(conflictRemoteVersion(*versions.Copy), remoteCopy)) {
		return false, fmt.Errorf("%w: 冲突副本已变化或缺少版本记录 %q", errConflictVersionChanged, copyClean)
	}

	if action == "delete_copy" || action == "keep_remote" {
		if err := clearCursor(); err != nil {
			return false, err
		}
		if remoteCopyExists {
			if err := provider.DeleteIfUnchanged(opCtx, backend, copyRemoteActual, conflictRemoteVersion(*versions.Copy)); err != nil && !errors.Is(err, provider.ErrNotFound) {
				return false, fmt.Errorf("delete remote conflict copy %q: %w", copyClean, err)
			}
		}
		if copyInfo, err = conflictLocalFile(localRoot, copyLocalActual, versions.Copy); err != nil {
			return false, err
		}
		if copyInfo != nil {
			if err := localRoot.Remove(filepath.FromSlash(copyLocalActual)); err != nil {
				return false, fmt.Errorf("remove local conflict copy %q: %w", copyClean, err)
			}
		}
		return false, commitBaseline(nil, []string{copyClean})
	}

	if versions.Copy == nil || versions.Main == nil || versions.Main.EntryType != string(engine.EntryFile) {
		return false, fmt.Errorf("%w: 缺少可验证的冲突文件版本 %q", errConflictVersionChanged, relClean)
	}
	if err := clearCursor(); err != nil {
		return false, err
	}
	winner := versions.Winner
	if winner == nil {
		mainInfo, err := conflictLocalFile(localRoot, relLocalActual, versions.Main)
		if err != nil {
			return false, err
		}
		if copyInfo == nil || mainInfo == nil {
			return false, fmt.Errorf("%w: 本地主文件或冲突副本已移走", errConflictVersionChanged)
		}
		expectedMain := conflictRemoteVersion(*versions.Main)
		if err := provider.CheckRemoteVersion(opCtx, backend, relRemoteActual, &expectedMain); err != nil {
			return false, fmt.Errorf("verify remote conflict main file: %w", err)
		}
		published, err := uploadLocalConflictWinner(opCtx, localRoot, backend, transformed, task.ID, copyLocalActual, relRemoteActual, copyInfo)
		if err != nil {
			return false, fmt.Errorf("publish local conflict winner %q: %w", relClean, err)
		}
		published.RelPath = relClean
		published.ParentPath = engine.ParentPath(relClean)
		published.LocalDev, published.LocalIno = versions.Copy.LocalDev, versions.Copy.LocalIno
		checkpointCtx, cancelCheckpoint := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancelCheckpoint()
		if err := s.store.RecordConflictWinner(checkpointCtx, current.ID, published); err != nil {
			return false, err
		}
		winner = &published
	}
	expectedWinner := conflictRemoteVersion(*winner)
	if err := provider.CheckRemoteVersion(opCtx, backend, relRemoteActual, &expectedWinner); err != nil {
		return false, fmt.Errorf("verify published conflict winner: %w", err)
	}

	// A checkpointed retry may find that the local rename already completed.
	if copyInfo, err = conflictLocalFile(localRoot, copyLocalActual, versions.Copy); err != nil {
		return false, err
	}
	if copyInfo != nil {
		mainInfo, err := conflictLocalFile(localRoot, relLocalActual, versions.Main)
		if err != nil {
			return false, err
		}
		if mainInfo == nil {
			return false, fmt.Errorf("%w: 本地主文件已移走", errConflictVersionChanged)
		}
		if err := localRoot.Rename(filepath.FromSlash(copyLocalActual), filepath.FromSlash(relLocalActual)); err != nil {
			return false, fmt.Errorf("promote local conflict copy %q: %w", copyClean, err)
		}
	}
	if fi, err := conflictLocalFile(localRoot, relLocalActual, winner); err != nil {
		return false, err
	} else if fi == nil {
		return false, fmt.Errorf("%w: 已发布的本地主文件不存在", errConflictVersionChanged)
	}
	if remoteCopyExists {
		if err := provider.DeleteIfUnchanged(opCtx, backend, copyRemoteActual, conflictRemoteVersion(*versions.Copy)); err != nil && !errors.Is(err, provider.ErrNotFound) {
			return false, fmt.Errorf("delete remote conflict copy %q: %w", copyClean, err)
		}
	}
	return false, commitBaseline([]store.TreeBaselineRow{*winner}, []string{copyClean})
}

func (s *Server) openTaskBackend(ctx context.Context, task store.SyncTask) (store.Remote, provider.Backend, error) {
	rem, err := s.store.GetRemote(ctx, s.cipher, task.RemoteID)
	if err != nil {
		return store.Remote{}, nil, fmt.Errorf("load remote: %w", err)
	}
	backend, err := s.openRemoteBackend(ctx, rem, task.RemotePath,
		task.CompressionEnabled, task.CompressionMode, task.CompressionLevel)
	if err != nil {
		return store.Remote{}, nil, fmt.Errorf("open remote backend: %w", err)
	}
	return rem, backend, nil
}

func (s *Server) resolveTaskActualPaths(ctx context.Context, task store.SyncTask, logicalRel string) (localActual, remoteActual string) {
	localActual = logicalRel
	remoteActual = logicalRel
	if !task.NormalizeNFC || s == nil || s.store == nil || logicalRel == "" {
		return localActual, remoteActual
	}
	if localTree, err := s.store.LoadLocalTree(ctx, task.ID); err == nil {
		if row, ok := localTree[logicalRel]; ok && row.RawRelPath != "" {
			localActual = row.RawRelPath
		} else {
			ancs := engine.AncestorDirs(logicalRel)
			for i := len(ancs) - 1; i >= 0; i-- {
				if row, ok := localTree[ancs[i]]; ok && row.RawRelPath != "" {
					localActual = row.RawRelPath + strings.TrimPrefix(logicalRel, ancs[i])
					break
				}
			}
		}
	}
	if remoteTree, err := s.store.LoadRemoteTree(ctx, task.ID); err == nil {
		if row, ok := remoteTree[logicalRel]; ok && row.RawRelPath != "" {
			remoteActual = row.RawRelPath
		} else {
			ancs := engine.AncestorDirs(logicalRel)
			for i := len(ancs) - 1; i >= 0; i-- {
				if row, ok := remoteTree[ancs[i]]; ok && row.RawRelPath != "" {
					remoteActual = row.RawRelPath + strings.TrimPrefix(logicalRel, ancs[i])
					break
				}
			}
		}
	}
	return localActual, remoteActual
}

func conflictLocalFile(root *os.Root, rel string, version *store.TreeBaselineRow) (os.FileInfo, error) {
	fi, err := root.Lstat(filepath.FromSlash(rel))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if version == nil || version.EntryType != string(engine.EntryFile) ||
		!engine.MatchesLocalVersion(engine.LocalEntry{
			EntryType: engine.EntryFile, Size: version.Size, ModTimeNs: version.LocalModTimeNs,
			Dev: version.LocalDev, Ino: version.LocalIno,
		}, fi) {
		return nil, fmt.Errorf("%w: 本地文件已变化或缺少版本记录 %q", errConflictVersionChanged, rel)
	}
	return fi, nil
}

func conflictRemoteVersion(version store.TreeBaselineRow) provider.RemoteEntry {
	var modTime time.Time
	if version.RemoteModTimeNs != 0 {
		modTime = time.Unix(0, version.RemoteModTimeNs)
	}
	return provider.RemoteEntry{
		IsDir: version.EntryType == string(engine.EntryDir), RemoteID: version.RemoteID, Size: version.RemoteSize,
		ModTime: modTime, HashAlgo: provider.HashAlgo(version.RemoteHashAlgo), Hash: version.RemoteHash, ETag: version.RemoteETag,
	}
}

func resolveSafePathWithinRoot(validRoot, rawRel string) (string, string, error) {
	if rawRel == "" {
		return "", "", nil
	}
	if !provider.ValidRelativePath(rawRel) {
		return "", "", fmt.Errorf("invalid relative path: %w", errInvalidConflictPath)
	}
	cleanRel := rawRel

	cleanRoot := filepath.Clean(validRoot)
	absPath := filepath.Join(cleanRoot, filepath.FromSlash(cleanRel))
	relCheck, err := filepath.Rel(cleanRoot, absPath)
	if err != nil || relCheck == "." || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("path escapes task root: %w", errInvalidConflictPath)
	}

	// Verify existing path segments and symlinks never escape validRoot.
	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		realRoot = cleanRoot
	}
	for probe := absPath; probe != cleanRoot && probe != filepath.Dir(probe); probe = filepath.Dir(probe) {
		if _, lerr := os.Lstat(probe); lerr == nil {
			resolved, rerr := filepath.EvalSymlinks(probe)
			if rerr != nil {
				return "", "", fmt.Errorf("resolve symlink %q: %w", cleanRel, errInvalidConflictPath)
			}
			relReal, rerr := filepath.Rel(realRoot, resolved)
			if rerr != nil || relReal == ".." || strings.HasPrefix(relReal, ".."+string(filepath.Separator)) {
				return "", "", fmt.Errorf("symlink escapes task root: %w", errInvalidConflictPath)
			}
			break
		}
	}

	return cleanRel, absPath, nil
}

func uploadLocalConflictWinner(
	ctx context.Context,
	root *os.Root,
	backend provider.Backend,
	transformed bool,
	taskID, sourcePath, relPath string,
	fi os.FileInfo,
) (store.TreeBaselineRow, error) {
	f, err := root.Open(filepath.FromSlash(sourcePath))
	if err != nil {
		return store.TreeBaselineRow{}, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return store.TreeBaselineRow{}, err
	}
	if !os.SameFile(fi, opened) || !opened.Mode().IsRegular() ||
		opened.Size() != fi.Size() || !opened.ModTime().Equal(fi.ModTime()) {
		return store.TreeBaselineRow{}, fmt.Errorf("%w: %q", errConflictVersionChanged, sourcePath)
	}

	caps := backend.Capabilities()
	var reader io.Reader = f
	var hasher hash.Hash
	var localHashAlgo string
	switch caps.PreferredHash {
	case provider.HashMD5:
		hasher = md5.New()
		localHashAlgo = string(provider.HashMD5)
	case provider.HashSHA1:
		hasher = sha1.New()
		localHashAlgo = string(provider.HashSHA1)
	case provider.HashSHA256:
		hasher = sha256.New()
		localHashAlgo = string(provider.HashSHA256)
	}
	if hasher != nil {
		reader = io.TeeReader(f, hasher)
	}

	modTime := fi.ModTime()
	size := fi.Size()
	remEntry, err := backend.Put(provider.WithFreshMetadata(ctx), relPath, reader, size, modTime)
	if err != nil {
		return store.TreeBaselineRow{}, err
	}
	if latest, err := f.Stat(); err != nil || latest.Size() != size || !latest.ModTime().Equal(modTime) {
		return store.TreeBaselineRow{}, fmt.Errorf("%w: %q", errConflictVersionChanged, sourcePath)
	}

	// Query authoritative remote metadata (real remote mtime, ETag, and ciphertext size for crypt).
	if stEntry, stErr := backend.Stat(provider.WithFreshMetadata(ctx), relPath); stErr == nil {
		remEntry = stEntry
	} else if errors.Is(stErr, provider.ErrAuthExpired) {
		return store.TreeBaselineRow{}, stErr
	}

	var localHash string
	if hasher != nil {
		localHash = hex.EncodeToString(hasher.Sum(nil))
	}
	remSize := remEntry.Size
	if remSize == 0 && !transformed && !caps.CompressionEnabled {
		remSize = size
	}
	var remModNs int64
	if !remEntry.ModTime.IsZero() {
		remModNs = remEntry.ModTime.UnixNano()
	}
	remHashAlgo := string(remEntry.HashAlgo)
	if remHashAlgo == string(provider.HashNone) {
		remHashAlgo = ""
	}

	return store.TreeBaselineRow{
		TaskID:          taskID,
		RelPath:         relPath,
		ParentPath:      engine.ParentPath(relPath),
		EntryType:       string(engine.EntryFile),
		Size:            size,
		LocalModTimeNs:  modTime.UnixNano(),
		LocalHashAlgo:   localHashAlgo,
		LocalHash:       localHash,
		RemoteID:        remEntry.RemoteID,
		RemoteSize:      remSize,
		RemoteModTimeNs: remModNs,
		RemoteHashAlgo:  remHashAlgo,
		RemoteHash:      remEntry.Hash,
		RemoteETag:      remEntry.ETag,
		SyncedAt:        time.Now().Unix(),
	}, nil
}
