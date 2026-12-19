package pan115

import (
	"errors"
	"fmt"
	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestPan115LifeAnchor(t *testing.T) {
	rows := []lifeRow{{ID: "11", Kind: 2, File: "3", Parent: "1"}, {ID: "9", Kind: 7}, {ID: "6"}}
	for _, cur := range []string{"", "a:5", "b:6", "a:12"} {
		if _, next, full, err := lifeDiff(rows, cur, "a:"); !full || next != "a:11" || err != nil {
			t.Fatal(cur, next, err)
		}
	}
	changes, next, full, err := lifeDiff(rows, "a:6", "a:")
	if err != nil || full || len(changes) != 1 || changes[0].ID != "3" || next != "a:11" {
		t.Fatal(changes, next, err)
	}
	if _, _, full, _ := lifeDiff(nil, "a:6", "a:"); !full {
		t.Fatal("empty feed accepted")
	}
}
func TestPan115LifeSharedWindow(t *testing.T) {
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.URL.Path != "/behavior/detail" {
			t.Error(r.URL)
		}
		fmt.Fprint(w, `{"state":true,"data":{"list":[{"id":"123","type":2,"file_id":"11","parent_id":"7"},{"id":"121","type":7}]}}`)
	}))
	defer srv.Close()
	for _, suffix := range []string{"A", "B"} {
		c := newCookieTestClient(t, srv.URL)
		c.cookie = "UID=987_" + suffix + "; CID=x; SEID=y"
		changes, _, full, err := c.Life115(t.Context(), "life115:987:100:121")
		if err != nil || full || len(changes) != 1 {
			t.Fatal(changes, err)
		}
	}
	if count.Load() != 1 {
		t.Fatal(count.Load())
	}
}
func TestPan115WideTree(t *testing.T) {
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		switch r.URL.Path {
		case "/files/get_info":
			fmt.Fprint(w, `{"state":true,"data":[{"cid":100,"pc":"root"}]}`)
		case "/files/downfolders":
			fmt.Fprint(w, `{"state":true,"data":{"has_next_page":false,"list":[`)
			for i := 0; i < 20; i++ {
				if i > 0 {
					fmt.Fprint(w, ",")
				}
				fmt.Fprintf(w, `{"fid":%d,"pid":100,"fn":"D%d"}`, 200+i, i)
			}
			fmt.Fprint(w, `]}}`)
		case "/files":
			if r.URL.Query().Get("cur") == "0" {
				fmt.Fprint(w, `{"state":true,"cid":100,"count":0,"data":[]}`)
				return
			}
			fmt.Fprint(w, `{"state":true,"cid":100,"count":20,"data":[`)
			for i := 0; i < 20; i++ {
				if i > 0 {
					fmt.Fprint(w, ",")
				}
				fmt.Fprintf(w, `{"cid":%d,"pid":100,"n":"D%d","pc":"child"}`, 200+i, i)
			}
			fmt.Fprint(w, `]}`)
		default:
			t.Error(r.URL)
		}
	}))
	defer srv.Close()
	c := newCookieTestClient(t, srv.URL)
	c.pageSize = 1000
	ctx := provider.WithFullListing(t.Context())
	entries, err := c.List(ctx, "")
	if err != nil || len(entries) != 20 {
		t.Fatal(err, entries)
	}
	for _, e := range entries {
		if _, err := c.List(ctx, e.RelPath); err != nil {
			t.Fatal(err)
		}
	}
	if count.Load() != 4 {
		t.Fatal(count.Load())
	}
}

func TestPan115LifeCooldownAcrossOperations(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c := newCookieTestClient(t, srv.URL)
	c.cookie = "UID=876_A; CID=x; SEID=y"
	if _, _, _, err := c.Life115(t.Context(), ""); !errors.Is(err, provider.ErrRecoveryRequired) {
		t.Fatal(err)
	}
	b := newCookieTestClient(t, srv.URL)
	b.cookie = "UID=876_B; CID=y; SEID=z"
	if _, err := b.cookieJSON(t.Context(), http.MethodPost, cookieWebAPI+"/files/move", nil, nil, false, nil); !errors.Is(err, provider.ErrRecoveryRequired) {
		t.Fatal(err)
	}
	if calls.Load() != 1 || time.Until(b.accountGate().blockedUntil) < 59*time.Minute {
		t.Fatal("failed to block second client")
	}
}
