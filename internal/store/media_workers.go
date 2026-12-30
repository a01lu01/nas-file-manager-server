package store

import "context"

// Trust active server leases, not the last heartbeat or the dashboard's
// truncated task list. Include HEIF exports and short-lived image previews.
func (s *Store) ActiveWorkerTasks(ctx context.Context, now int64) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT node,count(*) FROM (
 SELECT worker_id AS node FROM media_checks WHERE state='leased' AND lease_expires_ms>?
 UNION ALL
 SELECT worker FROM gallery_derivatives WHERE state='leased' AND expires_ms>?
 ) GROUP BY node`, now, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	totals := make(map[string]int)
	for rows.Next() {
		var id string
		var count int
		if err := rows.Scan(&id, &count); err != nil {
			return nil, err
		}
		totals[id] = count
	}
	return totals, rows.Err()
}
