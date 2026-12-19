package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chenbin3625/OpenSync-fnOS/internal/engine"
	"github.com/chenbin3625/OpenSync-fnOS/internal/fnos"
	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
	"github.com/chenbin3625/OpenSync-fnOS/internal/provider/pan115"
	"github.com/chenbin3625/OpenSync-fnOS/internal/store"
)

type oauthSessionStore struct {
	mu       sync.Mutex
	pan115QR map[string]pan115QRSessionEntry
}

func newOAuthSessionStore() *oauthSessionStore {
	return &oauthSessionStore{pan115QR: make(map[string]pan115QRSessionEntry)}
}

func (o *oauthSessionStore) pruneLocked(now time.Time) {
	for id, entry := range o.pan115QR {
		if now.After(entry.ExpiresAt) {
			delete(o.pan115QR, id)
			closePan115QRSession(entry)
		}
	}
}

func (o *oauthSessionStore) Close() {
	o.mu.Lock()
	defer o.mu.Unlock()
	for id, entry := range o.pan115QR {
		delete(o.pan115QR, id)
		closePan115QRSession(entry)
	}
}

func (s *Server) resolveProxy(ctx context.Context, override string) string {
	override = strings.TrimSpace(override)
	if override != "" {
		return override
	}
	if settings, err := s.store.GetSettings(ctx); err == nil {
		return strings.TrimSpace(settings.ProxyURL)
	}
	return ""
}

func (s *Server) remoteProxySnapshot(ctx context.Context, rem store.Remote) (resolved string, inherited *string, err error) {
	if proxyURL := strings.TrimSpace(rem.ProxyURL); proxyURL != "" {
		return proxyURL, nil, nil
	}
	settings, err := s.store.GetSettings(ctx)
	if err != nil {
		return "", nil, err
	}
	return strings.TrimSpace(settings.ProxyURL), &settings.ProxyURL, nil
}

func (s *Server) openRemoteBackend(
	ctx context.Context,
	rem store.Remote,
	remotePath string,
	compressionEnabled bool,
	compressionMode string,
	compressionLevel int,
) (provider.Backend, error) {
	return s.openRemoteBackendWithProxyOptions(ctx, rem, remotePath, nil, true, compressionEnabled, compressionMode, compressionLevel)
}

func (s *Server) openRemoteBackendWithProxy(ctx context.Context, rem store.Remote, remotePath string, resolvedProxyURL *string) (provider.Backend, error) {
	return s.openRemoteBackendWithProxyOptions(ctx, rem, remotePath, resolvedProxyURL, true, false, "", 0)
}

func (s *Server) openRemoteBackendWithProxyOptions(
	ctx context.Context,
	rem store.Remote,
	remotePath string,
	resolvedProxyURL *string,
	persistCredentialRefresh bool,
	compressionEnabled bool,
	compressionMode string,
	compressionLevel int,
) (provider.Backend, error) {
	if s.factory == nil {
		return nil, errors.New("storage provider factory is not initialized")
	}
	driver, err := provider.ParseDriverType(rem.Driver)
	if err != nil {
		return nil, err
	}
	return s.factory.Open(ctx, provider.RemoteSpec{
		ID:                    rem.ID,
		Revision:              rem.Revision,
		Driver:                driver,
		Config:                rem.Config,
		ProxyURL:              rem.ProxyURL,
		ResolvedProxyURL:      resolvedProxyURL,
		CryptEnabled:          rem.CryptEnabled,
		CryptConfig:           rem.CryptConfig,
		CompressionEnabled:    compressionEnabled,
		CompressionMode:       compressionMode,
		CompressionLevel:      compressionLevel,
		RateLimitQPS:          rem.RateLimitQPS,
		RemoteRoot:            remotePath,
		SkipCredentialRefresh: !persistCredentialRefresh,
	})
}

func (s *Server) validateSMBTaskRoot(ctx context.Context, rem store.Remote, remotePath string) error {
	if rem.Driver != string(provider.DriverSMB) {
		return nil
	}
	clean := strings.Trim(strings.TrimSpace(remotePath), "/")
	if clean == "" {
		return errors.New("SMB 任务根必须包含共享名称，请从顶层共享列表中选择")
	}
	share := strings.SplitN(clean, "/", 2)[0]
	proxyURL, _, err := s.remoteProxySnapshot(ctx, rem)
	if err != nil {
		return err
	}
	probe := withoutCrypt(rem)
	backend, err := s.openRemoteBackendWithProxyOptions(ctx, probe, "", &proxyURL, false, false, "", 0)
	if err != nil {
		return fmt.Errorf("SMB 共享校验失败: %w", err)
	}
	defer backend.Close()
	entries, err := backend.List(ctx, "")
	if err != nil {
		return fmt.Errorf("SMB 共享校验失败: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir && strings.EqualFold(strings.TrimSpace(entry.Name), share) {
			return nil
		}
	}
	return fmt.Errorf("SMB 共享 %q 不可用，请从顶层共享列表中选择", share)
}

func withoutCrypt(rem store.Remote) store.Remote {
	rem.CryptEnabled = false
	rem.CryptConfig = nil
	return rem
}

// validateTaskSMBRoot rejects task roots that do not name an existing SMB
// share. Non-SMB remotes and missing remotes are left to the normal task path.
func (s *Server) validateTaskSMBRoot(ctx context.Context, remoteID, remotePath string) error {
	rem, err := s.store.GetRemote(ctx, s.cipher, strings.TrimSpace(remoteID))
	if isNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("读取网盘配置失败: %w", err)
	}
	if rem.Driver != string(provider.DriverSMB) {
		return nil
	}
	if !provider.ValidSMBTaskRoot(remotePath) {
		return errors.New("SMB 任务根必须包含共享名称，请从顶层共享列表中选择")
	}
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return s.validateSMBTaskRoot(probeCtx, rem, remotePath)
}

func (s *Server) openSMBBrowseBackend(
	ctx context.Context,
	rem store.Remote,
	browsePath string,
	resolvedProxyURL *string,
) (provider.Backend, string, bool, error) {
	if rem.Driver != string(provider.DriverSMB) || !rem.CryptEnabled {
		backend, err := s.openRemoteBackendWithProxy(ctx, rem, "", resolvedProxyURL)
		return backend, browsePath, false, err
	}
	clean := strings.Trim(strings.TrimSpace(browsePath), "/")
	if clean == "" {
		probe := withoutCrypt(rem)
		backend, err := s.openRemoteBackendWithProxy(ctx, probe, "", resolvedProxyURL)
		return backend, "", true, err
	}
	backend, err := s.openRemoteBackendWithProxy(ctx, rem, clean, resolvedProxyURL)
	return backend, "", true, err
}

// effectiveS3Provider resolves the provider that preset defaults should be
// based on, including the implicit AWS/Other selection for blank providers.
func (s *Server) handleUpdateRemote(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Name                *string           `json:"name"`
		Config              map[string]string `json:"config"`
		ProxyURL            *string           `json:"proxy_url"`
		CryptEnabled        *bool             `json:"crypt_enabled"`
		CryptConfig         map[string]string `json:"crypt_config"`
		PreserveSyncHistory bool              `json:"preserve_sync_history"`
		RateLimitQPS        *float64          `json:"rate_limit_qps"`
		PollingIntervalSec  *int              `json:"polling_interval_sec"`
		BandwidthUpKBps     *int              `json:"bandwidth_up_kbps"`
		BandwidthDownKBps   *int              `json:"bandwidth_down_kbps"`
		ScheduleEnabled     *bool             `json:"schedule_enabled"`
		ScheduleGrid        json.RawMessage   `json:"schedule_grid"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	if req.PollingIntervalSec != nil && (*req.PollingIntervalSec < 10 || *req.PollingIntervalSec > 86400) {
		writeError(w, http.StatusBadRequest, "INVALID_POLLING_INTERVAL", "处理周期必须在 10 到 86400 秒之间")
		return
	}
	if req.BandwidthUpKBps != nil && *req.BandwidthUpKBps < 0 {
		writeError(w, http.StatusBadRequest, "INVALID_BANDWIDTH", "上传限速不能为负数")
		return
	}
	if req.BandwidthDownKBps != nil && *req.BandwidthDownKBps < 0 {
		writeError(w, http.StatusBadRequest, "INVALID_BANDWIDTH", "下载限速不能为负数")
		return
	}
	var scheduleGrid *[][]bool
	if trimmedGrid := bytes.TrimSpace(req.ScheduleGrid); len(trimmedGrid) > 0 {
		var grid [][]bool
		if string(trimmedGrid) != "null" {
			if err := json.Unmarshal(trimmedGrid, &grid); err != nil {
				writeError(w, http.StatusBadRequest, "INVALID_SCHEDULE_GRID", "排程网格格式不正确")
				return
			}
			if err := store.ValidateScheduleGrid(grid); err != nil {
				writeError(w, http.StatusBadRequest, "INVALID_SCHEDULE_GRID", err.Error())
				return
			}
		}
		scheduleGrid = &grid
	}

	edit := func(existing *store.Remote) error {
		if req.RateLimitQPS != nil && *req.RateLimitQPS != existing.RateLimitQPS {
			if err := provider.ValidateConfiguredQPS(*req.RateLimitQPS); err != nil {
				return err
			}
		}
		if raw, ok := req.Config["rate_limit_qps"]; ok && raw != existing.Config["rate_limit_qps"] {
			if err := validateRemoteQPS(nil, req.Config); err != nil {
				return err
			}
		}
		if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
			existing.Name = strings.TrimSpace(*req.Name)
		}
		if req.ProxyURL != nil {
			existing.ProxyURL = strings.TrimSpace(*req.ProxyURL)
		}
		if req.RateLimitQPS != nil {
			existing.RateLimitQPS = *req.RateLimitQPS
		}
		if req.CryptEnabled != nil {
			existing.CryptEnabled = *req.CryptEnabled
		}
		if req.PollingIntervalSec != nil {
			existing.PollingIntervalSec = *req.PollingIntervalSec
		}
		if req.BandwidthUpKBps != nil {
			existing.BandwidthUpKBps = *req.BandwidthUpKBps
		}
		if req.BandwidthDownKBps != nil {
			existing.BandwidthDownKBps = *req.BandwidthDownKBps
		}
		if req.ScheduleEnabled != nil {
			existing.ScheduleEnabled = *req.ScheduleEnabled
		}
		if scheduleGrid != nil {
			existing.ScheduleGrid = *scheduleGrid
		}

		if !provider.DriverType(existing.Driver).Valid() {
			return provider.ErrUnsupported
		}
		oldAccessToken, oldRefreshToken := existing.Config["access_token"], existing.Config["refresh_token"]
		oldCookie := existing.Config["cookie"]
		credentialsChanged := false
		if req.Config != nil {
			if existing.Config == nil {
				existing.Config = map[string]string{}
			}
			for key, value := range req.Config {
				if value == "********" || (store.IsRemoteSecretKey(key) && strings.TrimSpace(value) == "") {
					continue
				}
				credentialsChanged = credentialsChanged || existing.Config[key] != value
				existing.Config[key] = value
			}
		}
		if req.RateLimitQPS != nil && *req.RateLimitQPS == 0 {
			if _, explicit := req.Config["rate_limit_qps"]; !explicit {
				delete(existing.Config, "rate_limit_qps")
			}
		}
		if req.Config != nil {
			refreshChanged := existing.Config["refresh_token"] != oldRefreshToken
			if refreshChanged && (strings.TrimSpace(req.Config["access_token"]) == "" || req.Config["access_token"] == "********") {
				delete(existing.Config, "access_token")
			}
			if (refreshChanged || existing.Config["access_token"] != oldAccessToken) && strings.TrimSpace(req.Config["token_expires_at"]) == "" {
				delete(existing.Config, "token_expires_at")
			}
			if err := pan115.ValidateConfig(existing.Config); err != nil {
				return err
			}
			keepPan115Credentials(existing.Config)
			if cookie := existing.Config["cookie"]; req.PreserveSyncHistory && oldCookie != "" && cookie != "" &&
				cookie != oldCookie && !pan115.SameCookieAccount(oldCookie, cookie) {
				return errors.New("保留同步历史时只能更新同一 115 账号的 Cookie，请选择更换账号或目录")
			}
		}
		if credentialsChanged {
			existing.Status = "ready"
			existing.LastError = ""
		}
		return nil
	}

	var saved store.Remote
	update := func() error {
		var err error
		saved, err = s.store.EditRemote(r.Context(), s.cipher, id, req.PreserveSyncHistory, edit)
		return err
	}
	var err error
	if s.scheduler != nil {
		err = s.scheduler.UpdateRemoteSettings(id, update)
	} else {
		err = update()
	}
	if isNotFound(err) {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "网盘不存在")
		return
	}
	if errors.Is(err, engine.ErrTaskAlreadyRunning) || errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "REMOTE_UPDATE_CONFLICT", "有任务正在运行或网盘配置已变化，请刷新后重试")
		return
	}
	if errors.Is(err, provider.ErrInvalidWebDAVConfig) {
		writeError(w, http.StatusBadRequest, "INVALID_WEBDAV_CONFIG", err.Error())
		return
	}
	if errors.Is(err, provider.ErrInvalidS3Config) {
		writeError(w, http.StatusBadRequest, "INVALID_S3_CONFIG", err.Error())
		return
	}
	if errors.Is(err, provider.ErrInvalidBoxConfig) {
		writeError(w, http.StatusBadRequest, "INVALID_BOX_CONFIG", err.Error())
		return
	}
	if errors.Is(err, provider.ErrInvalidAzureBlobConfig) {
		writeError(w, http.StatusBadRequest, "INVALID_AZUREBLOB_CONFIG", err.Error())
		return
	}
	if errors.Is(err, provider.ErrInvalidSeafileConfig) {
		writeError(w, http.StatusBadRequest, "INVALID_SEAFILE_CONFIG", err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "REMOTE_UPDATE_FAILED", err.Error())
		return
	}
	if s.scheduler != nil {
		_ = s.scheduler.ReloadTasks(context.Background())
	}
	writeData(w, http.StatusOK, newRemoteResponse(saved))
}

func (s *Server) loadRemoteTasks(w http.ResponseWriter, r *http.Request) (string, []store.SyncTask, bool) {
	id := r.PathValue("id")
	if _, err := s.store.GetRemote(r.Context(), s.cipher, id); isNotFound(err) {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "网盘不存在")
		return "", nil, false
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "REMOTE_READ_FAILED", err.Error())
		return "", nil, false
	}

	tasks, err := s.store.ListTasks(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "TASKS_LIST_FAILED", err.Error())
		return "", nil, false
	}
	return id, tasks, true
}

func (s *Server) handlePauseRemote(w http.ResponseWriter, r *http.Request) {
	id, tasks, ok := s.loadRemoteTasks(w, r)
	if !ok {
		return
	}

	affected := 0
	for _, t := range tasks {
		if t.RemoteID != id {
			continue
		}
		if s.scheduler != nil {
			if err := s.scheduler.Pause(t.ID); err == nil {
				affected++
			}
		} else {
			if err := s.store.UpdateTaskStatus(r.Context(), t.ID, engine.StatusPaused, ""); err == nil {
				affected++
				if s.wsHub != nil {
					s.wsHub.Broadcast("task.state", map[string]any{"task_id": t.ID, "status": engine.StatusPaused})
				}
			}
		}
	}

	writeData(w, http.StatusOK, map[string]any{
		"remote_id": id,
		"affected":  affected,
	})
}

func (s *Server) handleResumeRemote(w http.ResponseWriter, r *http.Request) {
	id, tasks, ok := s.loadRemoteTasks(w, r)
	if !ok {
		return
	}

	affected := 0
	var toRun []string
	for _, t := range tasks {
		if t.RemoteID != id || t.Status != engine.StatusPaused {
			continue
		}
		if s.scheduler != nil {
			resumeCtx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
			err := s.scheduler.Unpause(resumeCtx, t.ID)
			cancel()
			if err == nil {
				affected++
				toRun = append(toRun, t.ID)
			} else if errors.Is(err, engine.ErrTaskAlreadyRunning) {
				affected++
			}
		} else {
			if err := s.store.UpdateTaskStatus(r.Context(), t.ID, engine.StatusIdle, ""); err == nil {
				affected++
				if s.wsHub != nil {
					s.wsHub.Broadcast("task.state", map[string]any{"task_id": t.ID, "status": engine.StatusIdle})
				}
			}
		}
	}
	if s.scheduler != nil && len(toRun) > 0 {
		s.scheduler.RunNowBatch(context.Background(), toRun, engine.TriggerResume)
	}

	writeData(w, http.StatusOK, map[string]any{
		"remote_id": id,
		"affected":  affected,
	})
}

func (s *Server) handleRunRemote(w http.ResponseWriter, r *http.Request) {
	id, tasks, ok := s.loadRemoteTasks(w, r)
	if !ok {
		return
	}

	var taskIDs []string
	for _, t := range tasks {
		if t.RemoteID != id || !t.Enabled || t.Status == engine.StatusCircuitOpen || t.Status == engine.StatusPaused {
			continue
		}
		taskIDs = append(taskIDs, t.ID)
	}

	triggered := 0
	if s.scheduler != nil && len(taskIDs) > 0 {
		triggered = s.scheduler.RunNowBatch(context.Background(), taskIDs, engine.TriggerManual)
	}

	writeData(w, http.StatusOK, map[string]any{
		"remote_id": id,
		"triggered": triggered,
	})
}

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	taskID := strings.TrimSpace(q.Get("task_id"))
	remoteID := strings.TrimSpace(q.Get("remote_id"))
	limit, _ := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
	runs, err := s.store.ListSyncRunsByFilter(r.Context(), taskID, remoteID, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "RUNS_LIST_FAILED", err.Error())
		return
	}
	writeData(w, http.StatusOK, runs)
}

func (s *Server) savedRemotePacer(rem store.Remote) *provider.AdaptivePacer {
	return s.factory.PacerForSpec(provider.RemoteSpec{
		ID: rem.ID, Driver: provider.DriverType(rem.Driver), Config: rem.Config, RateLimitQPS: rem.RateLimitQPS,
	})
}

func (s *Server) probeRemoteConnection(ctx context.Context, rem store.Remote, proxyURL string, persistCredentialRefresh bool) (accountInfo map[string]any, latencyMs int64, testErr error) {
	start := time.Now()
	defer func() {
		latencyMs = time.Since(start).Milliseconds()
	}()
	rem.RateLimitQPS = provider.EffectiveQPS(provider.RemoteSpec{
		Driver: provider.DriverType(rem.Driver), Config: rem.Config, RateLimitQPS: rem.RateLimitQPS,
	})

	var updateCredentials func(map[string]string) error
	if persistCredentialRefresh {
		updateCredentials = provider.NewCredentialUpdater(provider.RemoteSpec{
			ID: rem.ID, Revision: rem.Revision, Driver: provider.DriverType(rem.Driver), Config: rem.Config,
		}, func(id string, revision int64, expected, changes map[string]string) error {
			return s.store.UpdateRemoteConfig(ctx, s.cipher, id, revision, expected, changes)
		})
	}

	if !provider.DriverType(rem.Driver).Valid() {
		return nil, 0, provider.ErrUnsupported
	}
	accountInfo, testErr = s.testPan115Remote(ctx, rem, proxyURL, updateCredentials)

	return accountInfo, latencyMs, testErr
}

func (s *Server) handleTestRemote(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rem, err := s.store.GetRemote(r.Context(), s.cipher, id)
	if isNotFound(err) {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "网盘不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "REMOTE_READ_FAILED", err.Error())
		return
	}

	proxyURL, inheritedProxy, err := s.remoteProxySnapshot(r.Context(), rem)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "SETTINGS_READ_FAILED", err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()

	accountInfo, latency, testErr := s.probeRemoteConnection(ctx, rem, proxyURL, true)

	if r.Context().Err() != nil {
		return
	}
	status, lastError := "ready", ""
	if testErr != nil {
		status, lastError = "error", testErr.Error()
		if errors.Is(testErr, provider.ErrAuthExpired) {
			status = "auth_expired"
		}
	}
	if err := s.store.UpdateRemoteStatusIfCurrent(r.Context(), rem, inheritedProxy, status, lastError); err != nil {
		if r.Context().Err() != nil {
			return
		}
		if errors.Is(err, store.ErrConflict) {
			writeError(w, http.StatusConflict, "REMOTE_TEST_STALE", "测试期间连接配置已变化，请重新测试")
		} else {
			writeError(w, http.StatusInternalServerError, "REMOTE_TEST_STATUS_FAILED", err.Error())
		}
		return
	}
	if testErr != nil {
		if rem.Driver == string(provider.DriverPan123) {
			setPan123RetryAfter(w, testErr)
		}
		writeData(w, http.StatusOK, map[string]any{
			"ok":         false,
			"latency_ms": latency,
			"message":    lastError,
		})
		return
	}

	resp := map[string]any{
		"ok":         true,
		"latency_ms": latency,
		"message":    "连接正常",
	}
	if accountInfo != nil {
		resp["account"] = accountInfo
	}
	writeData(w, http.StatusOK, resp)
}

func (s *Server) handleBrowseRemote(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	browsePath := r.URL.Query().Get("path")
	if !provider.ValidTaskRoot(browsePath) {
		writeError(w, http.StatusBadRequest, "INVALID_REMOTE_PATH", "远端路径包含不支持的目录段")
		return
	}

	rem, err := s.store.GetRemote(r.Context(), s.cipher, id)
	if isNotFound(err) {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "网盘不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "REMOTE_READ_FAILED", err.Error())
		return
	}
	proxyURL, inheritedProxy, err := s.remoteProxySnapshot(r.Context(), rem)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "SETTINGS_READ_FAILED", err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()

	backend, backendPath, smbCryptRoot, err := s.openSMBBrowseBackend(ctx, rem, browsePath, &proxyURL)
	if err != nil {
		writeError(w, http.StatusBadRequest, "BACKEND_OPEN_FAILED", err.Error())
		return
	}
	defer backend.Close()

	entries, err := backend.List(ctx, backendPath)
	if err != nil {
		if errors.Is(err, provider.ErrAuthExpired) {
			if updateErr := s.store.UpdateRemoteStatusIfCurrent(r.Context(), rem, inheritedProxy, "auth_expired", err.Error()); errors.Is(updateErr, store.ErrConflict) {
				writeError(w, http.StatusConflict, "REMOTE_BROWSE_STALE", "浏览期间连接配置已变化，请重试")
				return
			}
			writeError(w, http.StatusUnauthorized, "AUTH_EXPIRED", err.Error())
			return
		}
		writeError(w, http.StatusBadGateway, "REMOTE_BROWSE_FAILED", err.Error())
		return
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	type browseEntry struct {
		Name    string `json:"name"`
		RelPath string `json:"rel_path"`
		IsDir   bool   `json:"is_dir"`
		Size    int64  `json:"size"`
		ModTime string `json:"mod_time"`
	}
	out := make([]browseEntry, 0, len(entries))
	for _, e := range entries {
		mt := ""
		if !e.ModTime.IsZero() {
			mt = e.ModTime.UTC().Format(time.RFC3339)
		}
		relPath := e.RelPath
		if smbCryptRoot && strings.TrimSpace(browsePath) != "" {
			relPath = path.Join(strings.Trim(browsePath, "/"), relPath)
		}
		out = append(out, browseEntry{
			Name:    e.Name,
			RelPath: relPath,
			IsDir:   e.IsDir,
			Size:    e.Size,
			ModTime: mt,
		})
	}

	writeData(w, http.StatusOK, map[string]any{
		"path":    browsePath,
		"entries": out,
	})
}

func parseOptionalJSONBool(raw json.RawMessage) (*bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, nil
	}
	var b bool
	if err := json.Unmarshal(trimmed, &b); err == nil {
		return &b, nil
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil, nil
		}
		switch strings.ToLower(s) {
		case "1", "true", "yes", "on":
			v := true
			return &v, nil
		case "0", "false", "no", "off":
			v := false
			return &v, nil
		default:
			return nil, fmt.Errorf("invalid boolean value %q", s)
		}
	}
	return nil, errors.New("invalid boolean field")
}

func parseAPIRFC3339(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC()
	}
	return time.Time{}
}

func parseAPIBool(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func parseAPIPosInt(raw string) int {
	if v, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && v > 0 {
		return v
	}
	return 0
}

func firstNonEmptyTrimmed(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func (s *Server) handleRunTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "SCHEDULER_UNAVAILABLE", "同步调度器未初始化")
		return
	}
	err := s.scheduler.RunNow(context.Background(), id, engine.TriggerManual)
	if writeTaskRemotePathConflictError(w, err) {
		return
	}
	if errors.Is(err, engine.ErrTaskAlreadyRunning) {
		writeError(w, http.StatusConflict, "ALREADY_RUNNING", "该任务已排队、正在同步或处理文件冲突")
		return
	}
	if isNotFound(err) {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "同步任务不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "TASK_RUN_FAILED", err.Error())
		return
	}
	s.writeTaskRunAccepted(w, id, engine.StatusRunning)
}

func (s *Server) handlePauseTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "SCHEDULER_UNAVAILABLE", "同步调度器未初始化")
		return
	}
	if err := s.scheduler.Pause(id); err != nil {
		writeError(w, http.StatusBadRequest, "TASK_PAUSE_FAILED", err.Error())
		return
	}
	writeData(w, http.StatusOK, map[string]string{"task_id": id, "status": "paused"})
}

func (s *Server) handleResumeTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "SCHEDULER_UNAVAILABLE", "同步调度器未初始化")
		return
	}
	resumeCtx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	err := s.scheduler.Resume(resumeCtx, id)
	cancel()
	if writeTaskRemotePathConflictError(w, err) {
		return
	}
	if errors.Is(err, engine.ErrTaskResolvingConflict) {
		writeError(w, http.StatusConflict, "CONFLICT_TASK_BUSY", "该任务正在处理文件冲突，请稍后重试")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "TASK_RESUME_FAILED", err.Error())
		return
	}
	writeData(w, http.StatusAccepted, map[string]string{"task_id": id, "status": s.scheduler.TaskRunStatus(id)})
}

func (s *Server) handleRescanTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "SCHEDULER_UNAVAILABLE", "同步调度器未初始化")
		return
	}
	if err := s.scheduler.Rescan(context.Background(), id); errors.Is(err, engine.ErrTaskAlreadyRunning) {
		writeError(w, http.StatusConflict, "ALREADY_RUNNING", "该任务已排队、正在同步或处理文件冲突")
		return
	} else if writeTaskRemotePathConflictError(w, err) {
		return
	} else if err != nil {
		writeError(w, http.StatusBadRequest, "TASK_RESCAN_FAILED", err.Error())
		return
	}
	s.writeTaskRunAccepted(w, id, engine.StatusScanning)
}

func (s *Server) handleApproveCircuit(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.scheduler == nil {
		writeError(w, http.StatusServiceUnavailable, "SCHEDULER_UNAVAILABLE", "同步调度器未初始化")
		return
	}
	var req struct {
		PlanID string `json:"plan_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || req.PlanID == "" {
		writeError(w, http.StatusBadRequest, "DELETE_PLAN_REQUIRED", "请先检查任务的删除计划")
		return
	}
	if err := s.scheduler.ApproveCircuit(r.Context(), id, req.PlanID); err != nil {
		if writeTaskRemotePathConflictError(w, err) {
			return
		}
		status := http.StatusBadRequest
		if errors.Is(err, engine.ErrDeletePlanChanged) || errors.Is(err, engine.ErrTaskAlreadyRunning) {
			status = http.StatusConflict
		}
		writeError(w, status, "CIRCUIT_APPROVE_FAILED", err.Error())
		return
	}
	s.writeTaskRunAccepted(w, id, engine.StatusScanning)
}

func (s *Server) writeTaskRunAccepted(w http.ResponseWriter, taskID, status string) {
	if s.scheduler.TaskQueued(taskID) {
		status = engine.StatusQueued
	}
	writeData(w, http.StatusAccepted, map[string]string{"task_id": taskID, "status": status})
}

func (s *Server) handleListTaskRuns(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 20
	}
	runs, err := s.store.ListSyncRuns(r.Context(), id, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "RUNS_LIST_FAILED", err.Error())
		return
	}
	writeData(w, http.StatusOK, runs)
}

func (s *Server) handleResolveConflict(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Action string `json:"action"` // acknowledge | delete_copy | keep_local | keep_remote
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	nextStatus := "resolved"
	switch req.Action {
	case "acknowledge":
		nextStatus = "acknowledged"
	case "delete_copy", "keep_local", "keep_remote":
	default:
		writeError(w, http.StatusBadRequest, "INVALID_ACTION", "不支持的冲突处理动作")
		return
	}
	c, err := s.store.GetConflict(r.Context(), id)
	if isNotFound(err) {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "冲突记录不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "CONFLICT_READ_FAILED", err.Error())
		return
	}
	if c.Status != "open" {
		writeError(w, http.StatusConflict, "CONFLICT_CLOSED", "此冲突记录已关闭或已失效")
		return
	}

	ctx := r.Context()
	var reconcileAfterRelease bool
	if nextStatus == "resolved" && s.scheduler != nil {
		var release func(bool)
		ctx, release, err = s.scheduler.AcquireTaskForConflict(ctx, c.TaskID, 30*time.Second)
		if err != nil {
			switch {
			case errors.Is(err, engine.ErrTaskResolvingConflict):
				writeError(w, http.StatusConflict, "CONFLICT_TASK_BUSY", "同一同步任务正在处理另一项文件冲突")
			case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
				writeError(w, http.StatusConflict, "TASK_STILL_RUNNING", "本次冲突处理未能开始，请重试")
			case isNotFound(err):
				writeError(w, http.StatusNotFound, "NOT_FOUND", "同步任务不存在")
			default:
				writeError(w, http.StatusInternalServerError, "TASK_READ_FAILED", err.Error())
			}
			return
		}
		defer func() { release(reconcileAfterRelease) }()
	}

	if err := s.store.ClaimConflict(ctx, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "NOT_FOUND", "冲突记录不存在")
		} else {
			writeError(w, http.StatusConflict, "CONFLICT_BUSY", "此冲突记录正在由其他请求处理")
		}
		return
	}
	claimed := true
	defer func() {
		if claimed {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			_ = s.store.ReleaseConflict(releaseCtx, id)
		}
	}()

	var reconcileDirectory bool
	commitCtx := ctx
	if nextStatus == "resolved" {
		reconcileDirectory, err = s.resolveConflictFiles(ctx, c, req.Action)
		if err != nil {
			code := http.StatusInternalServerError
			errCode := "CONFLICT_FILES_FAILED"
			if errors.Is(err, errConflictVersionChanged) || errors.Is(err, provider.ErrRemoteChanged) {
				code = http.StatusConflict
				errCode = "CONFLICT_FILES_CHANGED"
			} else if errors.Is(err, errConflictModeForbidden) {
				code = http.StatusConflict
				errCode = "CONFLICT_MODE_FORBIDDEN"
			} else if errors.Is(err, errInvalidConflictPath) {
				code = http.StatusBadRequest
				errCode = "INVALID_CONFLICT_PATH"
			} else if errors.Is(err, fnos.ErrPathNotAuthorized) {
				code = http.StatusForbidden
				errCode = "PATH_NOT_AUTHORIZED"
			}
			writeError(w, code, errCode, fmt.Sprintf("执行冲突文件处理失败: %v", err))
			return
		}
		// File writes already succeeded. Persist their outcome even if the client disconnects.
		var cancel context.CancelFunc
		commitCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
	}

	if err := s.store.ResolveConflict(commitCtx, id, nextStatus); err != nil {
		writeError(w, http.StatusInternalServerError, "CONFLICT_RESOLVE_FAILED", err.Error())
		return
	}
	claimed = false
	reconcileAfterRelease = reconcileDirectory
	writeData(w, http.StatusOK, map[string]string{
		"id":     id,
		"status": nextStatus,
	})
}

func (s *Server) handleAcknowledgeAllConflicts(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RemoteID string `json:"remote_id"`
		TaskID   string `json:"task_id"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
			return
		}
	}
	acknowledged, err := s.store.AcknowledgeAllConflicts(r.Context(), req.RemoteID, req.TaskID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "CONFLICTS_ACK_ALL_FAILED", err.Error())
		return
	}
	writeData(w, http.StatusOK, map[string]int64{
		"acknowledged": acknowledged,
	})
}
