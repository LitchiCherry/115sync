package pan115

import (
	"context"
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
	if _, err := c.cookieTree(t.Context(), Entry{FID: "100", PickCode: "abc"}, nil); !errors.Is(err, ErrInconsistentListing) {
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

func TestCookieTreeAdaptiveSplit(t *testing.T) {
	for i, test := range []struct {
		name string
		slow bool
	}{
		{name: "large"},
		{name: "statistics timeout", slow: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				switch {
				case q.Get("cid") == "200" && q.Get("cur") == "0":
					if test.slow {
						<-r.Context().Done()
						return
					}
					fmt.Fprintf(w, `{"state":true,"cid":200,"count":%d,"data":[{"fid":500,"cid":300,"n":"child.txt"}]}`, treeFileSplitThreshold+1)
				case q.Get("cid") == "200" && q.Get("cur") == "1":
					fmt.Fprint(w, `{"state":true,"cid":200,"count":2,"data":[{"cid":300,"pid":200,"n":"B","pc":"bbb"},{"fid":501,"cid":200,"n":"root.txt"}]}`)
				case q.Get("cid") == "300" && q.Get("cur") == "0":
					fmt.Fprint(w, `{"state":true,"cid":300,"count":1,"data":[{"fid":500,"cid":300,"n":"child.txt"}]}`)
				case r.URL.Path == "/files/downfolders" && q.Get("pickcode") == "bbb":
					fmt.Fprint(w, `{"state":true,"data":{"has_next_page":false,"list":[]}}`)
				default:
					t.Errorf("unexpected request %s", r.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer srv.Close()
			c := newCookieTestClient(t, srv.URL)
			c.cookie = fmt.Sprintf("UID=%d_A; CID=x; SEID=y", 9101+i)
			ctx := provider.WithFullListing(t.Context())
			provider.FullListing(ctx).Store(scanKey{c, "A"}, scanDir{entry: Entry{FID: "200", PickCode: "aaa", IsDir: true}})
			a, err := c.List(ctx, "A")
			if err != nil || len(a) != 2 || a[1].RelPath != "A/root.txt" {
				t.Fatalf("split parent: %v %v", a, err)
			}
			b, err := c.List(ctx, "A/B")
			if err != nil || len(b) != 1 || b[0].RelPath != "A/B/child.txt" {
				t.Fatalf("batched child: %v %v", b, err)
			}
		})
	}
}

func TestCookieTreeDuplicateDirectoryCanBeQuarantined(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files":
			fmt.Fprint(w, `{"state":true,"cid":200,"count":0,"data":[]}`)
		case "/files/downfolders":
			fmt.Fprint(w, `{"state":true,"data":{"has_next_page":false,"list":[{"fid":301,"pid":200,"fn":"duplicate"},{"fid":302,"pid":200,"fn":"duplicate"},{"fid":303,"pid":200,"fn":"other"}]}}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()
	c := newCookieTestClient(t, srv.URL)
	c.cookie = "UID=9103_A; CID=x; SEID=y"
	ctx := provider.WithFullListing(t.Context())
	scan := provider.FullListing(ctx)
	scan.Store(scanKey{c, "A"}, scanDir{entry: Entry{FID: "200", PickCode: "aaa", IsDir: true}})
	entries, err := c.List(ctx, "A")
	if err != nil || len(entries) != 3 || entries[0].RelPath != entries[1].RelPath {
		t.Fatalf("expected both candidates for quarantine, got %v %v", entries, err)
	}
	if _, found := scan.Load(scanKey{c, "A/duplicate"}); found {
		t.Fatal("ambiguous subtree was published")
	}
	other, err := c.List(ctx, "A/other")
	if err != nil || len(other) != 0 {
		t.Fatalf("unaffected subtree: %v %v", other, err)
	}
}

func TestPan115ListingQueueReportsWaitAndCancels(t *testing.T) {
	c := newCookieTestClient(t, "")
	c.cookie = "UID=9121_A; CID=x; SEID=y"
	gate := c.accountGate()
	if err := gate.mu.lock(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	defer gate.mu.unlock()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	waiting := make(chan *provider.ListingWait, 1)
	ctx = provider.WithListingProgress(ctx, func(update provider.ListingProgress) {
		if update.Wait != nil {
			waiting <- update.Wait
		}
	})
	done := make(chan error, 1)
	go func() {
		_, err := c.List(ctx, "A")
		done <- err
	}()
	select {
	case wait := <-waiting:
		if wait.Reason != "等待同一 115 账号的上一条请求结束" || wait.Since.IsZero() {
			t.Fatalf("unexpected wait: %+v", wait)
		}
	case <-time.After(time.Second):
		t.Fatal("queued listing did not report its wait")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("listing did not cancel while the account lock was held")
	}
}

func TestCookieTreeRecoversWithDirectListing(t *testing.T) {
	for i, status := range []int{http.StatusOK, http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var direct atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				switch {
				case q.Get("cid") == "200" && q.Get("cur") == "0":
					fmt.Fprint(w, `{"state":true,"cid":200,"count":0,"data":[]}`)
				case r.URL.Path == "/files/downfolders":
					w.WriteHeader(status)
					if status == http.StatusOK {
						// A valid envelope with an incomplete directory page.
						fmt.Fprint(w, `{"state":true,"data":{"has_next_page":true,"list":[]}}`)
					}
				case q.Get("cid") == "200" && q.Get("cur") == "1":
					direct.Add(1)
					fmt.Fprint(w, `{"state":true,"cid":200,"count":1,"data":[{"cid":300,"pid":200,"n":"B","pc":"bbb"}]}`)
				case q.Get("cid") == "300" && q.Get("cur") == "1":
					direct.Add(1)
					fmt.Fprint(w, `{"state":true,"cid":300,"count":1,"data":[{"fid":500,"cid":300,"n":"file.txt"}]}`)
				default:
					t.Errorf("unexpected request %s", r.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer srv.Close()
			c := newCookieTestClient(t, srv.URL)
			c.cookie = fmt.Sprintf("UID=%d_A; CID=x; SEID=y", 9150+i)
			ctx := provider.WithFullListing(t.Context())
			provider.FullListing(ctx).Store(scanKey{c, "A"}, scanDir{entry: Entry{FID: "200", PickCode: "aaa", IsDir: true}})
			entries, err := c.List(ctx, "A")
			if status == http.StatusTooManyRequests {
				if !errors.Is(err, provider.ErrRateLimited) || direct.Load() != 0 {
					t.Fatalf("scan must honor cooldown: direct calls=%d, error=%v", direct.Load(), err)
				}
				return
			}
			if err != nil || len(entries) != 1 || !entries[0].IsDir {
				t.Fatalf("fallback parent: %v %v", entries, err)
			}
			entries, err = c.List(ctx, "A/B")
			if err != nil || len(entries) != 1 || entries[0].RelPath != "A/B/file.txt" || direct.Load() != 2 {
				t.Fatalf("fallback child: %v %v (direct calls=%d)", entries, err, direct.Load())
			}
		})
	}
}
