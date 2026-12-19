package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chenbin3625/OpenSync-fnOS/internal/engine"
	"github.com/chenbin3625/OpenSync-fnOS/internal/store"
)

const (
	testCryptVaultPass = "test-vault-pass"
	testCryptVaultSalt = "test-vault-salt"
	testFixtureUser    = "test-user"
	testFixturePass    = "test-pass"
)

func triggerAndWaitSyncRun(
	t *testing.T,
	ctx context.Context,
	handler http.Handler,
	sched *engine.Scheduler,
	taskID string,
) store.SyncRun {
	t.Helper()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/tasks/"+taskID+"/run", nil))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /api/v1/tasks/%s/run failed: %d %s", taskID, rec.Code, rec.Body.String())
	}

	waitCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := sched.WaitTaskIdle(waitCtx, taskID); err != nil {
		t.Fatalf("WaitTaskIdle(%s): %v", taskID, err)
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tasks/"+taskID+"/runs?limit=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/tasks/%s/runs failed: %d %s", taskID, rec.Code, rec.Body.String())
	}
	var runsResp struct {
		Data []store.SyncRun `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &runsResp); err != nil {
		t.Fatalf("decode task runs response: %v", err)
	}
	if len(runsResp.Data) == 0 {
		t.Fatalf("expected at least 1 sync run for task %s", taskID)
	}
	run := runsResp.Data[0]
	if run.Status != "success" || run.FailedCnt != 0 {
		t.Fatalf("sync run did not succeed cleanly: %+v", run)
	}
	return run
}

func writeLocalTestFile(t *testing.T, rootDir, relPath string, data []byte) {
	t.Helper()
	abs := filepath.Join(rootDir, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", abs, err)
	}
	if err := os.WriteFile(abs, data, 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", abs, err)
	}
}

func readLocalTestFile(t *testing.T, rootDir, relPath string) []byte {
	t.Helper()
	abs := filepath.Join(rootDir, filepath.FromSlash(relPath))
	data, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", abs, err)
	}
	return data
}

func buildDeterministicBytes(n int, marker string) []byte {
	buf := make([]byte, n)
	copy(buf, marker)
	for i := len(marker); i < n; i++ {
		buf[i] = byte((i*31 + 17) & 0xff)
	}
	return buf
}
