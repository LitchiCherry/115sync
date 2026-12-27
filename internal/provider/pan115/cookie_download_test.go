package pan115

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/chenbin3625/OpenSync-fnOS/internal/provider"
)

func TestPan115CookieOpenDirectWebResume(t *testing.T) {
	var calls atomic.Int32
	const account = "UID=317302_A1_1; CID=cid-value; SEID=seid-value; KID=kid-value"
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := calls.Add(1)
		if r.UserAgent() != "115sync-test" {
			t.Error("download User-Agent changed")
		}
		switch r.URL.Path {
		case "/files/download":
			if call != 1 || r.Method != http.MethodGet || r.URL.Query().Get("pickcode") != "abc" || r.URL.Query().Get("local") != "1" || r.Header.Get("Cookie") != account {
				t.Error("invalid Web request")
			}
			fmt.Fprintf(w, `{"state":true,"file_id":"300","file_url":"%s/content"}`, "http://"+r.Host)
		case "/content":
			if call != 2 || r.Header.Get("Range") != "bytes=2-" || r.Header.Get("Cookie") != "" {
				t.Error("wrong range or credentials forwarded")
			}
			w.Header().Set("Content-Range", "bytes 2-4/5")
			w.WriteHeader(http.StatusPartialContent)
			fmt.Fprint(w, "cde")
		default:
			t.Error("unexpected redirect or request")
			http.Error(w, "unexpected", 400)
		}
	}))
	defer cloud.Close()
	c := newCookieTestClient(t, cloud.URL)
	c.userAgent = "115sync-test"
	c.cookie = account
	defer cookieAccountGates.Delete(c.accountID())
	c.cache.setDirLocked("100", "", []Entry{{Name: "test", FID: "300", PickCode: "abc", Size: 5}})
	body, err := c.Open(t.Context(), "test", 2)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil || string(data) != "cde" || calls.Load() != 2 {
		t.Fatalf("resume: %q err=%v calls=%d", data, err, calls.Load())
	}
}

func TestPan115WebDownloadLink(t *testing.T) {
	for _, raw := range []string{
		`{"data":{"file_id":300,"file_url":"https://cdn.115.com/file"}}`,
		`{"data":{"abc":{"file_id":"300","file_url":"https://cdn.115.com/file"}}}`,
	} {
		if link, err := webDownloadLink([]byte(raw), "300", "abc"); err != nil || link != "https://cdn.115.com/file" {
			t.Fatalf("wrong link: %s %v", link, err)
		}
	}
	if _, err := webDownloadLink([]byte(`{"file_id":301,"file_url":"https://cdn.115.com/file"}`), "300", "abc"); !errors.Is(err, provider.ErrRemoteChanged) {
		t.Fatalf("mismatched file: %v", err)
	}
	if _, err := webDownloadLink([]byte(`{"data":{"other":{"file_id":300,"file_url":"https://cdn.115.com/file"}}}`), "300", "abc"); err == nil {
		t.Fatal("accepted unrelated pickcode")
	}
}

func TestPan115CookieOpenLargeFileDirectWeb(t *testing.T) {
	var calls atomic.Int32
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) != 1 || r.URL.Path != "/files/download" || r.Method != http.MethodPost || r.PostFormValue("data") == "" {
			t.Error("expected only an encrypted Web POST")
		}
		// A Web authentication error must not trigger a second API request.
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer cloud.Close()
	c := newCookieTestClient(t, cloud.URL)
	c.cookie = "UID=317303_A1_1; CID=cid-value; SEID=seid-value"
	defer cookieAccountGates.Delete(c.accountID())
	c.cache.setDirLocked("100", "", []Entry{{Name: "video", FID: "301", PickCode: "xyz", Size: 200_000_000}})
	body, err := c.Open(t.Context(), "video", 0)
	if body != nil {
		body.Close()
	}
	if !errors.Is(err, provider.ErrAuthExpired) || calls.Load() != 1 {
		t.Fatalf("Web POST: err=%v calls=%d", err, calls.Load())
	}
}
