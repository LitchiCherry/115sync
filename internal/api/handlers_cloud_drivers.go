package api

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/oklog/ulid/v2"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
	"github.com/chenbin3625/OpenSync-fnOS/internal/provider/pan115"
	"github.com/chenbin3625/OpenSync-fnOS/internal/store"
)

const pan115QRSessionTTL = 5 * time.Minute

func newTestRemoteHTTPClient(rem store.Remote, proxyURL string, timeout time.Duration) (*http.Client, bool, error) {
	insecure := parseAPIBool(rem.Config["insecure_skip_verify"])
	client, err := provider.NewHTTPClient(proxyURL, insecure, timeout)
	return client, insecure, err
}

type pan115QRSessionEntry struct {
	mu              *sync.Mutex
	Session         *pan115.DeviceAuthSession
	HTTPClient      *http.Client
	PassportBaseURL string
	ExpiresAt       time.Time
}

func closePan115QRSession(entry pan115QRSessionEntry) {
	if entry.HTTPClient != nil {
		entry.HTTPClient.CloseIdleConnections()
	}
}

func (o *oauthSessionStore) putPan115QR(sid string, entry pan115QRSessionEntry) {
	o.mu.Lock()
	o.pruneLocked(time.Now())
	if prev, exists := o.pan115QR[sid]; exists {
		closePan115QRSession(prev)
	}
	o.pan115QR[sid] = entry
	o.mu.Unlock()
}

func (o *oauthSessionStore) deletePan115QR(sid string) {
	o.mu.Lock()
	entry, ok := o.pan115QR[sid]
	delete(o.pan115QR, sid)
	o.mu.Unlock()
	if ok {
		closePan115QRSession(entry)
	}
}

func NewPan115Opener() provider.Pan115Opener {
	return func(_ context.Context, opts provider.Pan115Options) (provider.Backend, error) {
		if opts.HTTPClient == nil {
			httpClient, err := provider.NewHTTPClient(opts.ProxyURL, opts.InsecureSkipVerify, 60*time.Second)
			if err != nil {
				return nil, err
			}
			opts.HTTPClient = httpClient
		}
		return pan115.NewClient(opts)
	}
}

func (s *Server) testPan115Remote(
	ctx context.Context,
	rem store.Remote,
	proxyURL string,
	updateCredentials func(map[string]string) error,
) (map[string]any, error) {
	httpClient, insecure, err := newTestRemoteHTTPClient(rem, proxyURL, 25*time.Second)
	if err != nil {
		return nil, err
	}
	defer httpClient.CloseIdleConnections()

	var onTokenUpdate func(string, string, time.Time)
	if updateCredentials != nil {
		onTokenUpdate = func(accessTok, refreshTok string, exp time.Time) {
			changes := map[string]string{}
			if accessTok != "" {
				changes["access_token"] = accessTok
			}
			if refreshTok != "" {
				changes["refresh_token"] = refreshTok
			}
			changes["token_expires_at"] = ""
			if !exp.IsZero() {
				changes["token_expires_at"] = exp.UTC().Format(time.RFC3339)
			}
			if len(changes) > 0 {
				_ = updateCredentials(changes)
			}
		}
	}
	opts := provider.Pan115Options{
		LoginMode:          rem.Config["login_mode"],
		Cookie:             rem.Config["cookie"],
		ClientID:           strings.TrimSpace(rem.Config["client_id"]),
		ClientSecret:       strings.TrimSpace(rem.Config["client_secret"]),
		AccessToken:        strings.TrimSpace(rem.Config["access_token"]),
		RefreshToken:       strings.TrimSpace(rem.Config["refresh_token"]),
		TokenExpiresAt:     parseAPIRFC3339(rem.Config["token_expires_at"]),
		RootFolderID:       strings.TrimSpace(rem.Config["root_folder_id"]),
		PageSize:           parseAPIPosInt(rem.Config["page_size"]),
		UploadConcurrency:  parseAPIPosInt(rem.Config["upload_concurrency"]),
		UserAgent:          strings.TrimSpace(rem.Config["user_agent"]),
		HTTPClient:         httpClient,
		ProxyURL:           proxyURL,
		InsecureSkipVerify: insecure,
		RateLimitQPS:       rem.RateLimitQPS,
		Pacer:              s.savedRemotePacer(rem),
		OnTokenUpdate:      onTokenUpdate,
		APIBaseURL:         strings.TrimSpace(rem.Config["api_base_url"]),
		PassportBaseURL:    strings.TrimSpace(rem.Config["passport_base_url"]),
		UploadBaseURL:      strings.TrimSpace(rem.Config["upload_base_url"]),
	}
	if s.pan115VerifyOptionsHook != nil {
		s.pan115VerifyOptionsHook(&opts)
	}
	client, err := pan115.NewClient(opts)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	res, err := client.Verify(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"user_id":     res.UserID,
		"nickname":    res.UserName,
		"vip_level":   res.VIPLevel,
		"used_bytes":  res.UsedSpace,
		"total_bytes": res.TotalSpace,
	}, nil
}

func keepPan115Credentials(cfg map[string]string) {
	if strings.EqualFold(strings.TrimSpace(cfg["login_mode"]), provider.Pan115LoginCookie) {
		cfg["login_mode"] = provider.Pan115LoginCookie
		for _, key := range []string{"client_id", "client_secret", "access_token", "refresh_token", "token_expires_at"} {
			delete(cfg, key)
		}
		return
	}
	// A missing mode is the original Open configuration.
	delete(cfg, "login_mode")
	delete(cfg, "cookie")
}

func (s *Server) handlePan115Verify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		LoginMode      string `json:"login_mode"`
		Cookie         string `json:"cookie"`
		ClientID       string `json:"client_id"`
		ClientSecret   string `json:"client_secret"`
		AccessToken    string `json:"access_token"`
		RefreshToken   string `json:"refresh_token"`
		TokenExpiresAt string `json:"token_expires_at"`
		RootFolderID   string `json:"root_folder_id"`
		ProxyURL       string `json:"proxy_url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	mode := strings.ToLower(strings.TrimSpace(req.LoginMode))
	if (mode == "" || mode == "open") && strings.TrimSpace(req.AccessToken) == "" && strings.TrimSpace(req.RefreshToken) == "" {
		writeError(w, http.StatusBadRequest, "MISSING_CREDENTIALS", "请先扫码授权或填写 115 开放平台 Access Token / Refresh Token")
		return
	}
	if err := pan115.ValidateConfig(map[string]string{
		"login_mode":       mode,
		"cookie":           req.Cookie,
		"access_token":     strings.TrimSpace(req.AccessToken),
		"refresh_token":    strings.TrimSpace(req.RefreshToken),
		"token_expires_at": strings.TrimSpace(req.TokenExpiresAt),
		"root_folder_id":   strings.TrimSpace(req.RootFolderID),
	}); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_PAN115_CONFIG", err.Error())
		return
	}

	proxyURL := s.resolveProxy(r.Context(), req.ProxyURL)
	httpClient, err := provider.NewHTTPClient(proxyURL, false, 25*time.Second)
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_PROXY_URL", err.Error())
		return
	}
	defer httpClient.CloseIdleConnections()

	opts := provider.Pan115Options{
		LoginMode:      mode,
		Cookie:         req.Cookie,
		ClientID:       strings.TrimSpace(req.ClientID),
		ClientSecret:   strings.TrimSpace(req.ClientSecret),
		AccessToken:    strings.TrimSpace(req.AccessToken),
		RefreshToken:   strings.TrimSpace(req.RefreshToken),
		TokenExpiresAt: parseAPIRFC3339(req.TokenExpiresAt),
		RootFolderID:   strings.TrimSpace(req.RootFolderID),
		HTTPClient:     httpClient,
		ProxyURL:       proxyURL,
	}
	if s.pan115VerifyOptionsHook != nil {
		s.pan115VerifyOptionsHook(&opts)
	}
	client, err := pan115.NewClient(opts)
	if err != nil {
		writeError(w, http.StatusBadRequest, "PAN115_INIT_FAILED", err.Error())
		return
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	res, err := client.Verify(ctx)
	if err != nil {
		status := http.StatusBadGateway
		code := "PAN115_VERIFY_FAILED"
		if errors.Is(err, provider.ErrAuthExpired) {
			status = http.StatusUnauthorized
			code = "PAN115_AUTH_FAILED"
		}
		writeError(w, status, code, err.Error())
		return
	}

	resp := map[string]any{
		"valid":        true,
		"user_id":      res.UserID,
		"user_name":    res.UserName,
		"vip_level":    res.VIPLevel,
		"total_space":  res.TotalSpace,
		"used_space":   res.UsedSpace,
		"remain_space": res.RemainSpace,
	}
	if mode != provider.Pan115LoginCookie {
		resp["access_token"] = res.AccessToken
		resp["refresh_token"] = res.RefreshToken
		resp["token_expires_at"] = ""
		if !res.TokenExpiresAt.IsZero() {
			resp["token_expires_at"] = res.TokenExpiresAt.UTC().Format(time.RFC3339)
		}
	}
	writeData(w, http.StatusOK, resp)
}

func (s *Server) handlePan115QRStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientID string `json:"client_id"`
		ProxyURL string `json:"proxy_url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", err.Error())
		return
	}
	clientID := strings.TrimSpace(req.ClientID)
	if clientID == "" {
		writeError(w, http.StatusBadRequest, "MISSING_CLIENT_ID", "请填写 115 开放平台 AppID (client_id)")
		return
	}

	proxyURL := s.resolveProxy(r.Context(), req.ProxyURL)
	httpClient, err := provider.NewHTTPClient(proxyURL, false, 20*time.Second)
	if err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_PROXY_URL", err.Error())
		return
	}

	passportBase := s.pan115PassportBaseURL
	sess, err := pan115.StartDeviceAuth(r.Context(), clientID, httpClient, passportBase)
	if err != nil {
		httpClient.CloseIdleConnections()
		writeError(w, http.StatusBadGateway, "PAN115_QR_START_FAILED", err.Error())
		return
	}

	qrImage, err := EncodeQRCodeSVGDataURL(sess.QRCode)
	if err != nil {
		httpClient.CloseIdleConnections()
		writeError(w, http.StatusInternalServerError, "PAN115_QR_RENDER_FAILED", err.Error())
		return
	}

	sid := ulid.Make().String()
	s.oauthSessions.putPan115QR(sid, pan115QRSessionEntry{
		mu:              &sync.Mutex{},
		Session:         sess,
		HTTPClient:      httpClient,
		PassportBaseURL: passportBase,
		ExpiresAt:       time.Now().Add(pan115QRSessionTTL),
	})

	writeData(w, http.StatusOK, map[string]any{
		"session_id":    sid,
		"qr_code_url":   sess.QRCode,
		"qr_code_image": qrImage,
		"expires_in":    int(pan115QRSessionTTL / time.Second),
	})
}

func (s *Server) handlePan115QRPoll(w http.ResponseWriter, r *http.Request) {
	sid := strings.TrimSpace(r.PathValue("sid"))
	s.oauthSessions.mu.Lock()
	entry, ok := s.oauthSessions.pan115QR[sid]
	expired := !ok || time.Now().After(entry.ExpiresAt)
	if ok && expired {
		delete(s.oauthSessions.pan115QR, sid)
	}
	s.oauthSessions.mu.Unlock()

	if expired {
		if ok {
			closePan115QRSession(entry)
		}
		writeData(w, http.StatusOK, map[string]any{
			"status":  "expired",
			"message": "二维码会话已过期，请刷新二维码重新扫码",
		})
		return
	}

	entry.mu.Lock()
	res, err := pan115.PollDeviceAuth(r.Context(), entry.Session, entry.HTTPClient, entry.PassportBaseURL)
	entry.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusBadGateway, "PAN115_QR_POLL_FAILED", err.Error())
		return
	}

	switch res.Status {
	case pan115.DeviceAuthStatusPending:
		writeData(w, http.StatusOK, map[string]any{
			"status":  "waiting",
			"message": "请使用 115 App 扫描二维码",
		})
	case pan115.DeviceAuthStatusScanned:
		writeData(w, http.StatusOK, map[string]any{
			"status":  "scanned",
			"message": "已扫码，请在 115 App 上确认授权",
		})
	case pan115.DeviceAuthStatusExpired, pan115.DeviceAuthStatusCanceled:
		s.oauthSessions.deletePan115QR(sid)
		writeData(w, http.StatusOK, map[string]any{
			"status":  "expired",
			"message": "二维码已过期或已取消，请刷新二维码重新扫码",
		})
	case pan115.DeviceAuthStatusAuthorized:
		s.oauthSessions.deletePan115QR(sid)
		resp := map[string]any{
			"status":        "confirmed",
			"access_token":  res.AccessToken,
			"refresh_token": res.RefreshToken,
			"expires_in":    res.ExpiresIn,
			"message":       "115 开放平台扫码授权成功",
		}
		if !res.ExpiresAt.IsZero() {
			resp["token_expires_at"] = res.ExpiresAt.UTC().Format(time.RFC3339)
		}
		writeData(w, http.StatusOK, resp)
	default:
		writeError(w, http.StatusBadGateway, "PAN115_QR_POLL_FAILED", res.Message)
	}
}

func (s *Server) handlePan115QRCancel(w http.ResponseWriter, r *http.Request) {
	sid := strings.TrimSpace(r.PathValue("sid"))
	s.oauthSessions.deletePan115QR(sid)
	writeData(w, http.StatusOK, map[string]any{"cancelled": sid})
}
