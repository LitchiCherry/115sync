package pan115

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SheltonZhu/115driver/pkg/crypto/m115"

	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
)

const (
	cookieWebAPI     = "https://webapi.115.com"
	cookieFileList   = cookieWebAPI + "/files"
	cookieUploadAPI  = "https://uplb.115.com"
	cookieAccountAPI = "https://my.115.com"
	cookieAppVersion = "36.0.1"
)

func validateCredentials(mode, cookie, access, refresh string) (string, error) {
	switch mode {
	case "", "open":
		if !usableCredential(access) && !usableCredential(refresh) {
			return "", fmt.Errorf("%w: pan115 requires access_token or refresh_token", provider.ErrAuthExpired)
		}
		return "", nil
	case provider.Pan115LoginCookie:
		header, _, err := parseAccountCookie(cookie)
		return header, err
	default:
		return "", errors.New("115 网盘登录方式必须为 open 或 cookie")
	}
}

func parseAccountCookie(cookie string) (header, uid string, err error) {
	cookie = strings.TrimSpace(cookie)
	if len(cookie) >= len("Cookie:") && strings.EqualFold(cookie[:len("Cookie:")], "Cookie:") {
		cookie = strings.TrimSpace(cookie[len("Cookie:"):])
	}
	pairs, err := http.ParseCookie(strings.TrimRight(cookie, "; \t"))
	invalid := errors.New("请填写本人 115 账号的完整 Cookie，包含 UID、CID 和 SEID，有 KID 时一并粘贴")
	if err != nil {
		return "", "", invalid
	}
	keys := []string{"UID", "CID", "SEID", "KID"}
	values := make(map[string]*http.Cookie, len(keys))
	for _, pair := range pairs {
		name := strings.ToUpper(pair.Name)
		switch name {
		case "UID", "CID", "SEID", "KID":
			if values[name] != nil {
				return "", "", invalid
			}
			pair.Name = name
			values[name] = pair
		}
	}
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		if pair := values[key]; pair != nil && strings.TrimSpace(pair.Value) != "" {
			parts = append(parts, pair.String())
		} else if key != "KID" {
			return "", "", invalid
		}
	}
	return strings.Join(parts, "; "), values["UID"].Value, nil
}

// SameCookieAccount compares the account component of the 115 UID, ignoring session changes.
func SameCookieAccount(previous, next string) bool {
	_, oldUID, oldErr := parseAccountCookie(previous)
	_, newUID, newErr := parseAccountCookie(next)
	if oldErr != nil || newErr != nil {
		return false
	}
	oldID, _, _ := strings.Cut(oldUID, "_")
	newID, _, _ := strings.Cut(newUID, "_")
	id, err := strconv.ParseUint(oldID, 10, 64)
	return err == nil && id > 0 && oldID == newID
}

func (c *Client) verifyCookie(ctx context.Context) (*VerifyResult, error) {
	query := url.Values{"ct": {"ajax"}, "ac": {"nav"}, "_": {strconv.FormatInt(time.Now().Unix(), 10)}}
	var account struct {
		UserID   flexInt64 `json:"user_id"`
		UserName string    `json:"user_name"`
	}
	if err := c.scanRequestData(ctx, cookieAccountAPI+"/", query, true, &account); err != nil {
		return nil, err
	}
	if account.UserID <= 0 {
		return nil, fmt.Errorf("%w: 115 Cookie 已失效，请更新 Cookie", provider.ErrAuthExpired)
	}
	if _, err := c.cookieFilesPage(ctx, c.rootFolderID, 1, 0); err != nil {
		return nil, err
	}
	var quota struct {
		Space struct {
			Total  userInfoSpaceSize `json:"all_total"`
			Used   userInfoSpaceSize `json:"all_use"`
			Remain userInfoSpaceSize `json:"all_remain"`
		} `json:"space_info"`
	}
	if err := c.scanRequestData(ctx, cookieWebAPI+"/files/index_info", nil, true, &quota); err != nil {
		return nil, err
	}
	return &VerifyResult{
		UserID:      int64(account.UserID),
		UserName:    account.UserName,
		TotalSpace:  parseJSONNumberInt64(quota.Space.Total.Size),
		UsedSpace:   parseJSONNumberInt64(quota.Space.Used.Size),
		RemainSpace: parseJSONNumberInt64(quota.Space.Remain.Size),
	}, nil
}

// requestLock serializes related 115 requests while allowing queued scans to stop.
type requestLock struct {
	once sync.Once
	slot chan struct{}
}

func (l *requestLock) lock(ctx context.Context, reason string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	l.once.Do(func() { l.slot = make(chan struct{}, 1) })
	select {
	case l.slot <- struct{}{}:
		return nil
	default:
	}
	provider.ReportListingWait(ctx, reason, time.Time{})
	select {
	case l.slot <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *requestLock) unlock() { <-l.slot }

type cookieAccountGate struct {
	loaded       bool
	life         lifeWindow
	mu           requestLock
	next         time.Time
	blockedUntil time.Time
}

var cookieAccountGates sync.Map
var errCookieEnvelope = errors.New("pan115 Cookie API 返回了无效响应")

func (c *Client) accountGate() *cookieAccountGate {
	id := c.accountID()
	gate, _ := cookieAccountGates.LoadOrStore(id, &cookieAccountGate{})
	return gate.(*cookieAccountGate)
}

func (c *Client) cookieFilesPage(ctx context.Context, cid string, limit, offset int64) (*filesListResp, error) {
	if err := c.cookieListMu.lock(ctx, "等待当前目录读取结束"); err != nil {
		return nil, err
	}
	defer c.cookieListMu.unlock()
	return c.cookiePageLocked(ctx, cid, limit, offset)
}

func (c *Client) cookiePageLocked(ctx context.Context, cid string, limit, offset int64) (*filesListResp, error) {
	return c.readCookiePage(ctx, cid, limit, offset, false)
}
func (c *Client) scanRequest(ctx context.Context, endpoint string, query url.Values, out any) error {
	return c.scanRequestData(ctx, endpoint, query, false, out)
}
func (c *Client) scanRequestData(ctx context.Context, endpoint string, query url.Values, extract bool, out any) error {
	_, err := c.cookieJSON(ctx, http.MethodGet, endpoint, query, nil, extract, out)
	return err
}

// Serialize Cookie control calls, including list, event, mutation and transfer
// initialization. Payload streams and OSS transfers never hold this lock.
func (c *Client) withAccount(ctx context.Context, do func() error) (result error) {
	gate := c.accountGate()
	if err := gate.mu.lock(ctx, "等待同一 115 账号的上一条请求结束"); err != nil {
		return err
	}
	defer gate.mu.unlock()
	uid := c.accountID()
	if err := gate.check(ctx, uid); err != nil {
		return err
	}
	before := gate.blockedUntil
	defer func() {
		if cooldownDB != nil && gate.blockedUntil.After(before) {
			persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := cooldownDB.Save115Cooldown(persist, uid, gate.blockedUntil); err != nil {
				result = fmt.Errorf("%w (冷却状态写入失败: %v)", result, err)
			}
		}
	}()
	if wait := time.Until(gate.next); wait > 0 {
		provider.ReportListingWait(ctx, "等待 115 账号请求间隔", gate.next)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	err := do()
	now := time.Now()
	gate.next = now.Add(2 * time.Second)
	var responseError *apiError
	var retryAfter time.Duration
	switch {
	case errors.Is(err, errCookieEnvelope):
		retryAfter = 30 * time.Minute
	case errors.As(err, &responseError) && (responseError.HTTPStatus == 405 || responseError.HTTPStatus == 403 || responseError.Code == 405 || responseError.Code == 403):
		retryAfter = max(30*time.Minute, responseError.RetryAfter)
	case errors.Is(err, provider.ErrRateLimited):
		retryAfter = max(30*time.Minute, provider.RateLimitRetryAfter(err))
	default:
		return err
	}
	gate.blockedUntil = now.Add(retryAfter)
	return gate.cooldownError(err)
}

func (g *cookieAccountGate) cooldownError(cause error) error {
	message := fmt.Sprintf("115 账号暂停至 %s", g.blockedUntil.Format(time.RFC3339))
	if cause != nil {
		message += "：" + cause.Error()
	}
	return fmt.Errorf("%w: %w", provider.ErrRecoveryRequired, &provider.RateLimitError{
		RetryAfter: time.Until(g.blockedUntil),
		Message:    message,
	})
}

func (c *Client) readCookiePage(ctx context.Context, cid string, limit, offset int64, recursive bool) (*filesListResp, error) {
	return c.readCookiePageWithTimeout(ctx, cid, limit, offset, recursive, 0)
}

func (c *Client) readCookiePageWithTimeout(ctx context.Context, cid string, limit, offset int64, recursive bool, timeout time.Duration) (*filesListResp, error) {
	query := url.Values{
		"aid":      {"1"},
		"cid":      {cid},
		"limit":    {strconv.FormatInt(limit, 10)},
		"offset":   {strconv.FormatInt(offset, 10)},
		"show_dir": {"1"},
		"fc_mix":   {"0"},
		"cur":      {"1"},
		"snap":     {"0"},
		"asc":      {"1"},
		"o":        {"file_name"},
		"format":   {"json"},
	}
	var out struct {
		CID   flexString `json:"cid"`
		Count *flexInt64 `json:"count"`
		Path  []struct {
			CID flexString `json:"cid"`
		} `json:"path"`
		Files []struct {
			FID      flexString `json:"fid"`
			CID      flexString `json:"cid"`
			PID      flexString `json:"pid"`
			Name     string     `json:"n"`
			Size     flexInt64  `json:"s"`
			SHA1     string     `json:"sha"`
			PickCode string     `json:"pc"`
			Time     flexString `json:"t"`
			UploadAt flexInt64  `json:"tp"`
		} `json:"data"`
	}
	if recursive {
		query.Set("cur", "0")
		query.Set("show_dir", "0")
		query.Set("count_folders", "0")
	}
	var err error
	if timeout == 0 {
		err = c.scanRequest(ctx, cookieFileList, query, &out)
	} else {
		// Count only time spent querying 115, excluding the shared account gate.
		err = c.withAccount(ctx, func() error {
			probeCtx, cancel := context.WithTimeoutCause(ctx, timeout, errTreeStatisticsTimeout)
			defer cancel()
			_, requestErr := c.cookieJSONLocked(probeCtx, http.MethodGet, cookieFileList, query, nil, false, &out)
			if errors.Is(requestErr, context.DeadlineExceeded) && context.Cause(probeCtx) == errTreeStatisticsTimeout {
				return errTreeStatisticsTimeout
			}
			return requestErr
		})
	}
	if err != nil {
		return nil, err
	}
	if out.Count == nil || out.Files == nil || (*out.Count == 0 && len(out.Files) > 0) {
		return nil, fmt.Errorf("%w: invalid 115 page for %s", ErrInconsistentListing, cid)
	}
	if n := len(out.Path); n > 0 {
		leaf := out.Path[n-1].CID
		if out.CID == "" {
			out.CID = leaf
		}
		if leaf != out.CID {
			return nil, ErrInconsistentListing
		}
	}
	if string(out.CID) != cid {
		return nil, fmt.Errorf("%w: 115 Cookie 连接无法访问目录 CID %s", ErrInconsistentListing, cid)
	}
	page := &filesListResp{Count: *out.Count, Data: make([]fileItem, 0, len(out.Files))}
	for _, file := range out.Files {
		fid, pid, kind := file.FID, file.CID, flexString("1")
		if fid == "" {
			fid, pid, kind = file.CID, file.PID, "0"
		}
		if recursive && (kind == "0" || pid == "") {
			return nil, ErrInconsistentListing
		}
		if fid == "" || file.Name == "" {
			return nil, errors.New("pan115 Cookie 文件列表缺少文件 ID 或名称")
		}
		mtime, err := strconv.ParseInt(string(file.Time), 10, 64)
		if err != nil {
			// The web file list returns local time for files and Unix time for folders.
			if parsed, err := time.ParseInLocation("2006-01-02 15:04", string(file.Time), time.FixedZone("UTC+8", 8*3600)); err == nil {
				mtime = parsed.Unix()
			}
		}
		page.Data = append(page.Data, fileItem{
			Fid: fid, Pid: pid, Fc: kind, Fn: file.Name, FS: file.Size,
			Sha1: file.SHA1, Pc: file.PickCode, Upt: flexInt64(mtime), UpPt: file.UploadAt,
		})
	}
	return page, nil
}

func (c *Client) cookieDownloadRequest(ctx context.Context, fileID, pickCode string, size int64) (*http.Request, error) {
	key := m115.GenerateKey()
	data, err := json.Marshal(map[string]string{"pickcode": pickCode, "user_id": c.accountID()})
	if err != nil {
		return nil, err
	}
	query := url.Values{"t": {strconv.FormatInt(time.Now().Unix(), 10)}}
	form := url.Values{"data": {m115.Encode(data, key)}}
	var encoded string
	headers, err := c.cookieJSON(ctx, http.MethodPost, DefaultAPIBaseURL+"/app/chrome/downurl", query, form, true, &encoded)
	var apiErr *apiError
	if errors.As(err, &apiErr) && apiErr.HTTPStatus == http.StatusFound {
		// Never replay credentials to Location. Request a fresh, UA-bound Web grant.
		return c.webDownloadRequest(ctx, fileID, pickCode, size)
	}
	if err != nil {
		return nil, err
	}
	decoded, err := decodeCookieDownload(encoded, key)
	if err != nil {
		return nil, err
	}
	link, err := decodeDownloadURL(decoded, fileID)
	if err != nil {
		if errors.Is(err, provider.ErrNotFound) {
			return nil, err
		}
		return nil, errors.New("pan115 Cookie API 返回了无效的下载链接数据")
	}
	return c.newCookieDownloadRequest(ctx, link, headers)
}

// Web GET with local=1 is limited to small files. Larger files require
// an encrypted POST and the temporary grant returned with the link.
func (c *Client) webDownloadRequest(ctx context.Context, fileID, pickCode string, size int64) (*http.Request, error) {
	const endpoint = cookieWebAPI + "/files/download"
	var raw json.RawMessage
	var headers http.Header
	var err error
	if size > 0 && size < 200_000_000 {
		query := url.Values{"pickcode": {pickCode}, "local": {"1"}}
		headers, err = c.cookieJSON(ctx, http.MethodGet, endpoint, query, nil, false, &raw)
	} else {
		key := m115.GenerateKey()
		payload, marshalErr := json.Marshal(map[string]any{"pickcode": pickCode, "local": 1})
		if marshalErr != nil {
			return nil, marshalErr
		}
		form := url.Values{"data": {m115.Encode(payload, key)}}
		var encoded string
		headers, err = c.cookieJSON(ctx, http.MethodPost, endpoint, nil, form, true, &encoded)
		if err == nil {
			raw, err = decodeCookieDownload(encoded, key)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("115 下载接口返回 302，Web 获取链接失败：%w", err)
	}
	link, err := webDownloadLink(raw, fileID, pickCode)
	if err != nil {
		return nil, err
	}
	return c.newCookieDownloadRequest(ctx, link, headers)
}

func webDownloadLink(raw []byte, fileID, pickCode string) (string, error) {
	// GET can return fields at the top level. POST can wrap a single
	// result in a map keyed by pickcode. Never select an arbitrary item.
	for depth := 0; depth < 3; depth++ {
		var item struct {
			ID   flexString      `json:"file_id"`
			URL  string          `json:"file_url"`
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal(raw, &item) != nil {
			break
		}
		if item.URL != "" {
			if fileID == "" || string(item.ID) != fileID {
				return "", fmt.Errorf("%w: 115 Web 下载文件 ID 与扫描结果不一致", provider.ErrRemoteChanged)
			}
			return item.URL, nil
		}
		if len(item.Data) != 0 {
			raw = item.Data
			continue
		}
		var items map[string]json.RawMessage
		if json.Unmarshal(raw, &items) != nil || len(items[pickCode]) == 0 {
			break
		}
		raw = items[pickCode]
	}
	return "", errors.New("115 Web 未返回有效的文件下载地址")
}

func (c *Client) newCookieDownloadRequest(ctx context.Context, link string, headers http.Header) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil || req.URL.Host == "" || req.URL.User != nil || (req.URL.Scheme != "https" && req.URL.Scheme != "http") {
		return nil, errors.New("pan115 Cookie 下载链接无效")
	}
	if req.URL.Scheme == "https" {
		host := strings.ToLower(req.URL.Hostname())
		if host == "115.com" || strings.HasSuffix(host, ".115.com") {
			req.Header.Set("Cookie", c.cookie)
		}
		if req.Header.Get("Cookie") != "" || host == "115cdn.com" || strings.HasSuffix(host, ".115cdn.com") {
			for _, cookie := range (&http.Response{Header: headers}).Cookies() {
				// Download grants are tied to the returned link. Keep account cookies scoped to 115.com.
				switch strings.ToUpper(cookie.Name) {
				case "UID", "CID", "SEID", "KID":
					continue
				}
				req.AddCookie(cookie)
			}
		}
	}
	return req, nil
}

func decodeCookieDownload(encoded string, key m115.Key) (data []byte, err error) {
	// The upstream codec can panic on a truncated RSA payload.
	defer func() {
		if recover() != nil {
			err = errors.New("pan115 Cookie 下载链接解码失败")
		}
	}()
	return m115.Decode(encoded, key)
}

// cookieJSON checks the Cookie API envelope before decoding response fields.
func (c *Client) cookieJSON(ctx context.Context, method, endpoint string, query, form url.Values, extractData bool, out any) (http.Header, error) {
	var headers http.Header
	err := c.withAccount(ctx, func() error {
		var e error
		headers, e = c.cookieJSONLocked(ctx, method, endpoint, query, form, extractData, out)
		return e
	})
	return headers, err
}
func (c *Client) cookieJSONLocked(ctx context.Context, method, endpoint string, query, form url.Values, extractData bool, out any) (http.Header, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	raw, headers, err := c.cookieRequest(ctx, method, endpoint, query, body)
	if err != nil {
		return nil, err
	}
	var env struct {
		State   *flexBool       `json:"state"`
		Errno   flexInt64       `json:"errno"`
		Code    flexInt64       `json:"code"`
		Error   flexString      `json:"error"`
		Msg     string          `json:"msg"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &env) != nil || env.State == nil {
		return nil, errCookieEnvelope
	}
	if !bool(*env.State) {
		code := int64(env.Errno)
		if code == 0 {
			code = int64(env.Code)
		}
		return nil, c.cookieAPIError(code, firstNonEmpty(string(env.Error), env.Msg, env.Message), headers)
	}
	if extractData {
		raw = env.Data
	}
	if out != nil && json.Unmarshal(raw, out) != nil {
		return nil, errors.New("pan115 Cookie API 返回了无法读取的数据")
	}
	c.onSuccess()
	return headers, nil
}

func (c *Client) cookieAPIError(code int64, message string, headers http.Header) error {
	retryAfter := parseRetryAfter(headers.Get("Retry-After"))
	aErr := &apiError{Code: code, Message: message, RetryAfter: retryAfter}
	switch {
	case aErr.isAuthError() || code == 990001 || strings.Contains(message, "请先登录") || strings.Contains(message, "请重新登录"):
		return fmt.Errorf("%w: 115 Cookie 已失效，请更新 Cookie", provider.ErrAuthExpired)
	case aErr.isRateLimited() || strings.Contains(message, "验证码") || strings.Contains(message, "风控") || strings.Contains(message, "操作频繁"):
		c.onRateLimit(retryAfter)
		return &provider.RateLimitError{RetryAfter: retryAfter, Message: "115 Cookie API 请求过于频繁"}
	case code == 70005 || code == 231011 || code == 50015:
		return fmt.Errorf("%w: 115 Cookie 文件不存在 (code=%d)", provider.ErrNotFound, code)
	case isAlreadyExistsError(aErr):
		return &apiError{Code: 20004, Message: "115 目录已存在"}
	default:
		// 115 error bodies sometimes carry request parameters. Keep only the code.
		return &apiError{Code: code, Message: "115 Cookie API 请求失败"}
	}
}

func (c *Client) cookieRequest(ctx context.Context, method, endpoint string, query url.Values, body io.Reader) ([]byte, http.Header, error) {
	if err := c.waitPacer(ctx); err != nil {
		return nil, nil, err
	}
	if c.cookieBaseURL != "" {
		parsed, err := url.Parse(endpoint)
		if err != nil {
			return nil, nil, err
		}
		endpoint = c.cookieBaseURL + parsed.Path
	}
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Cookie", c.cookie)
	req.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	budget := reportHTTPWait(req.Context(), c.httpClient.Timeout)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, nil, fmt.Errorf("115 接口请求失败：%w", describeHTTPTimeout(err, budget))
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return nil, nil, fmt.Errorf("%w: 115 Cookie 已失效，请更新 Cookie", provider.ErrAuthExpired)
	case http.StatusTooManyRequests:
		retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"))
		c.onRateLimit(retryAfter)
		return nil, nil, &provider.RateLimitError{RetryAfter: retryAfter, Message: "115 Cookie API 请求过于频繁"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, &apiError{HTTPStatus: resp.StatusCode, RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After")), Message: "115 Cookie API 请求失败"}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return raw, resp.Header, describeHTTPTimeout(err, budget)
}

func reportHTTPWait(ctx context.Context, timeout time.Duration) time.Duration {
	budget := timeout
	if limit, ok := ctx.Deadline(); ok && (budget <= 0 || time.Until(limit) < budget) {
		budget = time.Until(limit)
	}
	var deadline time.Time
	if budget > 0 {
		deadline = time.Now().Add(budget)
	}
	provider.ReportListingWait(ctx, "等待 115 接口响应", deadline)
	return budget
}

func describeHTTPTimeout(err error, budget time.Duration) error {
	if errors.Is(err, context.DeadlineExceeded) && budget > 0 {
		return fmt.Errorf("115 接口在 %s 内未返回完整响应：%w", budget.Round(time.Millisecond), err)
	}
	return err
}
