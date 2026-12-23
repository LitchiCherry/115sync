package store

import (
	"context"
	"encoding/json"
	"fmt"
)

// SaveTaskScanProgress stores the latest scan separately from transfer outcome.
func (s *Store) SaveTaskScanProgress(ctx context.Context, taskID string, progress json.RawMessage) error {
	if !json.Valid(progress) {
		return fmt.Errorf("invalid task scan progress")
	}
	_, err := s.writeDB.ExecContext(ctx, `INSERT INTO task_scan_progress(task_id, progress_json)
		VALUES (?, ?) ON CONFLICT(task_id) DO UPDATE SET progress_json=excluded.progress_json`, taskID, string(progress))
	return err
}

func (s *Store) LatestTaskScanProgress(ctx context.Context) (map[string]json.RawMessage, error) {
	rows, err := s.readDB.QueryContext(ctx, "SELECT task_id, progress_json FROM task_scan_progress")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]json.RawMessage)
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		if json.Valid([]byte(raw)) {
			out[id] = json.RawMessage(raw)
		}
	}
	return out, rows.Err()
}
