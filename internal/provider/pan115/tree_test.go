package pan115

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
)

func TestCookieTreeBatch(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/files" && q.Get("cur") == "1" && q.Get("cid") == "100":
			fmt.Fprint(w, `{"state":true,"cid":100,"count":1,"data":[{"cid":200,"pid":100,"n":"A","pc":"abc"}]}`)
		case r.URL.Path == "/files/downfolders" && q.Get("pickcode") == "abc" && q.Get("page") == "1":
			fmt.Fprint(w, `{"state":true,"data":{"has_next_page":1,"list":[{"fid":400,"pid":300,"fn":"empty"}]}}`)
		case r.URL.Path == "/files/downfolders" && q.Get("page") == "2":
			fmt.Fprint(w, `{"state":true,"data":{"has_next_page":0,"list":[{"fid":300,"pid":200,"fn":"B"}]}}`)
		case r.URL.Path == "/files" && q.Get("cur") == "0" && q.Get("show_dir") == "0" && q.Get("count_folders") == "0" && q.Get("cid") == "200":
			fmt.Fprint(w, `{"state":true,"path":[{"cid":0},{"cid":200}],"count":1,"data":[{"fid":500,"cid":300,"n":"test.txt","s":42}]}`)
		default:
			t.Errorf("unexpected %s", r.URL)
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	c := newCookieTestClient(t, srv.URL)
	ctx := provider.WithFullListing(t.Context())
	for i, path := range []string{"", "A", "A/B", "A/B/empty"} {
		entries, err := c.List(ctx, path)
		if err != nil || len(entries) != []int{1, 1, 2, 0}[i] {
			t.Fatalf("%s: %v %v", path, entries, err)
		}
		if i == 2 && (entries[1].RelPath != "A/B/test.txt" || entries[1].Size != 42) {
			t.Fatal(entries)
		}
	}
	if calls.Load() != 4 {
		t.Fatal(calls.Load())
	}
}
func TestCookieTreeAccountStop(t *testing.T) {
	for _, code := range []int{200, 403, 405, 429} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Retry-After", "3600")
				w.WriteHeader(code)
			}))
			defer srv.Close()
			a, b := newCookieTestClient(t, srv.URL), newCookieTestClient(t, srv.URL)
			a.cookie = fmt.Sprintf("UID=%d_A; CID=x; SEID=y", code)
			b.cookie = fmt.Sprintf("UID=%d_B; CID=z; SEID=w", code)
			for _, c := range []*Client{a, b} {
				if _, err := c.List(provider.WithFullListing(t.Context()), ""); !errors.Is(err, provider.ErrRecoveryRequired) {
					t.Fatal(err)
				}
			}
			if calls.Load() != 1 || time.Until(a.accountGate().blockedUntil) < 29*time.Minute {
				t.Fatal("account cooldown missing")
			}
		})
	}
}
func TestCookieTreeDuplicate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"state":true,"data":{"has_next_page":false,"list":[{"fid":1,"pid":100,"fn":"A"},{"fid":1,"pid":100,"fn":"A"}]}}`)
	}))
	defer srv.Close()
	c := newCookieTestClient(t, srv.URL)
	if _, err := c.cookieTree(t.Context(), Entry{FID: "100", PickCode: "abc"}); !errors.Is(err, ErrInconsistentListing) {
		t.Fatal(err)
	}
}

func TestCookieTreeIncompleteListingStops(t *testing.T) {
	for _, body := range []string{
		`{"state":true,"cid":100,"path":[{"cid":101}],"count":0,"data":[]}`,
		`{"state":true,"cid":100,"count":2,"data":[]}`,
		`{"state":true,"cid":100,"data":[]}`,
		`{"state":false,"errno":70005}`,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
		c := newCookieTestClient(t, srv.URL)
		entries, err := c.List(provider.WithFullListing(t.Context()), "")
		srv.Close()
		if entries != nil || !errors.Is(err, provider.ErrRemoteChanged) || errors.Is(err, provider.ErrNotFound) {
			t.Fatalf("unsafe listing %s: %v %v", body, entries, err)
		}
	}
}
