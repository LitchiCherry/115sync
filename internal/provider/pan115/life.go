package pan115

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
)

type CooldownStore interface {
	Load115Cooldown(context.Context, string) (time.Time, error)
	Save115Cooldown(context.Context, string, time.Time) error
}

var cooldownDB CooldownStore

// SetCooldownStore is called once, before the server accepts work.
func SetCooldownStore(db CooldownStore) { cooldownDB = db }

type lifeRow struct {
	ID     flexString `json:"id"`
	File   flexString `json:"file_id"`
	Parent flexString `json:"parent_id"`
	Kind   flexInt64  `json:"type"`
}
type lifeWindow struct {
	mu   sync.Mutex
	at   time.Time
	rows []lifeRow
}

func (c *Client) CookieEventsEnabled() bool { return c.cookie != "" }
func (c *Client) accountID() string {
	_, uid, _ := parseAccountCookie(c.cookie)
	id, _, _ := strings.Cut(uid, "_")
	return id
}

// Read one bounded Web window for all tasks on this UID. Require the exact
// previous anchor. A missing anchor (including a restored deletion), reversed
// order or overflow triggers reconciliation, not a guessed sequence of changes.
func (c *Client) Life115(ctx context.Context, cursor string) ([]provider.Life115Change, string, bool, error) {
	if c.cookie == "" {
		return nil, "", true, provider.ErrUnsupported
	}
	g := c.accountGate()
	w := &g.life
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, "", false, err
	}
	if time.Since(w.at) >= 5*time.Minute {
		var reply struct {
			Data struct {
				List []lifeRow `json:"list"`
			} `json:"data"`
		}
		q := url.Values{"limit": {"1000"}, "offset": {"0"}, "type": {""}, "date": {""}}
		err := c.scanRequest(ctx, cookieWebAPI+"/behavior/detail", q, &reply)
		if err != nil {
			// Only a definite absence of the endpoint permits a normal scan.
			var api *apiError
			if errors.As(err, &api) && api.HTTPStatus == 404 {
				return nil, "", true, nil
			}
			return nil, "", false, err
		}
		if reply.Data.List == nil {
			return nil, "", false, fmt.Errorf("%w: 115 事件响应缺少列表", provider.ErrRecoveryRequired)
		}
		w.rows = reply.Data.List
		w.at = time.Now()
	} else {
		g.mu.Lock()
		err := g.check(ctx, c.accountID())
		g.mu.Unlock()
		if err != nil {
			return nil, "", false, err
		}
	}
	return lifeDiff(w.rows, cursor, "life115:"+c.accountID()+":"+c.rootFolderID+":")
}

func lifeDiff(rows []lifeRow, cursor, prefix string) ([]provider.Life115Change, string, bool, error) {
	// Without a real event ID there is no safe anchor.
	if len(rows) == 0 {
		return nil, "", true, nil
	}
	next := prefix + string(rows[0].ID)
	var changes []provider.Life115Change
	var prev uint64
	for i, e := range rows {
		id, err := strconv.ParseUint(string(e.ID), 10, 64)
		if err != nil || id == 0 || (i > 0 && id >= prev) {
			return nil, "", true, nil
		}
		prev = id
		if cursor == "" || !strings.HasPrefix(cursor, prefix) {
			return nil, next, true, nil
		}
		if prefix+string(e.ID) == cursor {
			return changes, next, false, nil
		}
		switch e.Kind {
		case 3, 4, 7, 8, 9, 10, 19:
			continue // star, preview or label only
		case 1, 2, 5, 6, 14, 17, 18, 20, 22, 23, 24:
		default:
			return nil, next, true, nil
		}
		if e.File == "" || (e.Parent == "" && e.Kind != 22) {
			return nil, next, true, nil
		}
		changes = append(changes, provider.Life115Change{ID: string(e.File), Parent: string(e.Parent), Kind: int(e.Kind)})
	}
	return nil, next, true, nil
}

func (g *cookieAccountGate) check(ctx context.Context, uid string) error {
	if !g.loaded && cooldownDB != nil {
		until, err := cooldownDB.Load115Cooldown(ctx, uid)
		if err != nil {
			return fmt.Errorf("%w: 115 冷却状态读取失败: %v", provider.ErrRecoveryRequired, err)
		}
		if until.After(g.blockedUntil) {
			g.blockedUntil = until
		}
		g.loaded = true
	}
	if time.Now().Before(g.blockedUntil) {
		return fmt.Errorf("%w: %w", provider.ErrRecoveryRequired, &provider.RateLimitError{
			RetryAfter: time.Until(g.blockedUntil),
			Message:    fmt.Sprintf("115 账号暂停至 %s", g.blockedUntil.Format(time.RFC3339)),
		})
	}
	return nil
}
