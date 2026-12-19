package provider

import (
	"context"
	"net/http"
	"sync"
)

// WPSOptions carries all settings required to construct the WPS cloud drive backend.
type WPSOptions struct {
	Cookie             string
	Mode               string
	UserAgent          string
	HTTPClient         *http.Client
	ProxyURL           string
	InsecureSkipVerify bool
	RateLimitQPS       float64
	Pacer              *AdaptivePacer
	LoginBaseURL       string
	PersonalBaseURL    string
	BusinessBaseURL    string
	Session            *WPSSession
	OnCookieUpdate     func(newCookie string)
}

// WPSOpener constructs a WPS Backend from WPSOptions.
type WPSOpener func(ctx context.Context, opts WPSOptions) (Backend, error)

var (
	wpsOpenerMu sync.RWMutex
	wpsOpenerFn WPSOpener
)

// RegisterWPSOpener registers the global WPS backend constructor used by
// Factory.Open and the rclone "wps" fs backend.
func RegisterWPSOpener(opener WPSOpener) {
	wpsOpenerMu.Lock()
	wpsOpenerFn = opener
	wpsOpenerMu.Unlock()
}

// GetWPSOpener returns the currently registered global WPSOpener, or nil.
func GetWPSOpener() WPSOpener {
	wpsOpenerMu.RLock()
	opener := wpsOpenerFn
	wpsOpenerMu.RUnlock()
	return opener
}
