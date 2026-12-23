package store

import (
	"encoding/json"
	"testing"
)

func TestTaskScanProgressSurvivesTaskStatusChanges(t *testing.T) {
	ctx := t.Context()
	s, cipher := openTestStore(t)
	_, task := seedRemoteAndTask(t, s, cipher, "remote-scan", "task-scan")
	raw := json.RawMessage(`{"local":{"done":true},"remote":{"done":true,"files":23}}`)
	if err := s.SaveTaskScanProgress(ctx, task.ID, raw); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateTaskStatus(ctx, task.ID, "idle", ""); err != nil {
		t.Fatal(err)
	}
	got, err := s.LatestTaskScanProgress(ctx)
	if err != nil || string(got[task.ID]) != string(raw) {
		t.Fatalf("scan result lost after task completion: %s, %v", got[task.ID], err)
	}
	task.RemotePath = "/another-directory"
	if err := s.UpdateTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	got, err = s.LatestTaskScanProgress(ctx)
	if err != nil || len(got) != 0 {
		t.Fatalf("changed task retained obsolete scan: %v, %v", got, err)
	}
}
