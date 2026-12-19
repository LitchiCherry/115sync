package provider

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"
)

// GuangYaPanOptions carries the settings required to construct the GuangYaPan client.
type GuangYaPanOptions struct {
	AccessToken           string
	RefreshToken          string
	TokenExpiresAt        time.Time
	ClientID              string
	ClientSecret          string
	DeviceID              string
	DeviceSign            string
	RootFolderID          string
	RootPath              string
	APIBaseURL            string
	AccountBaseURL        string
	UserAgent             string
	HTTPClient            *http.Client
	ProxyURL              string
	InsecureSkipVerify    bool
	RateLimitQPS          float64
	Pacer                 *AdaptivePacer
	UploadConcurrency     int
	OnCredentialUpdate    func(map[string]string) error
	SkipCredentialRefresh bool
}

// GuangYaPanOpener constructs a GuangYaPan Backend from GuangYaPanOptions.
// Registered via RegisterGuangYaPanOpener to keep internal/provider decoupled from
// internal/provider/guangyapan without circular imports.
type GuangYaPanOpener func(ctx context.Context, opts GuangYaPanOptions) (Backend, error)

var (
	guangYaPanOpenerMu sync.RWMutex
	guangYaPanOpenerFn GuangYaPanOpener
)

// RegisterGuangYaPanOpener registers the global GuangYaPan backend constructor used by Factory.Open.
func RegisterGuangYaPanOpener(opener GuangYaPanOpener) {
	guangYaPanOpenerMu.Lock()
	guangYaPanOpenerFn = opener
	guangYaPanOpenerMu.Unlock()
}

// GetGuangYaPanOpener returns the currently registered global GuangYaPanOpener, or nil if unset.
func GetGuangYaPanOpener() GuangYaPanOpener {
	guangYaPanOpenerMu.RLock()
	fn := guangYaPanOpenerFn
	guangYaPanOpenerMu.RUnlock()
	return fn
}

func guangYaPanOptions(get func(string) string) GuangYaPanOptions {
	return GuangYaPanOptions{
		AccessToken:           strings.TrimSpace(get("access_token")),
		RefreshToken:          strings.TrimSpace(get("refresh_token")),
		TokenExpiresAt:        parseRFC3339Time(get("token_expires_at")),
		ClientID:              strings.TrimSpace(get("client_id")),
		ClientSecret:          get("client_secret"),
		DeviceID:              strings.TrimSpace(get("device_id")),
		DeviceSign:            strings.TrimSpace(get("device_sign")),
		RootFolderID:          strings.TrimSpace(get("root_folder_id")),
		RootPath:              strings.TrimSpace(get("root_path")),
		APIBaseURL:            strings.TrimSpace(get("api_base_url")),
		AccountBaseURL:        strings.TrimSpace(get("account_base_url")),
		UserAgent:             strings.TrimSpace(get("user_agent")),
		RateLimitQPS:          parsePositiveFloat(get("rate_limit_qps")),
		UploadConcurrency:     parsePositiveInt(get("upload_concurrency")),
		SkipCredentialRefresh: parseBoolFlag(get("skip_credential_refresh")),
	}
}
