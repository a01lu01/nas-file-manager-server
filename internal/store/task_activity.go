package store

import (
	"context"
	"encoding/json"
)

// TaskActivity reads existing task state without checking NAS files or changing a task.
// For tasks owned by another account it only selects the fields needed for a summary.
type TaskActivity struct {
	TaskNumber              string
	ID, RootID, Kind, State string
	Path, Protocol          string
	ErrorCode, CleanupError string
	ExpectedSize, UpdatedMS int64
	OtherAccount            bool
}

func (s *Store) ListTaskActivity(ctx context.Context, owner string, administrationRoots []string) ([]TaskActivity, error) {
	roots, err := json.Marshal(administrationRoots)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
	WITH admin_roots AS (SELECT value FROM json_each(?2)),
	own_protocol AS (
		SELECT id,root_id,
			CASE WHEN json_extract(record_json,'$.DeferredCleanup') IS NOT NULL THEN 'upload_cleanup' WHEN json_extract(record_json,'$.Deferred') THEN 'upload_finalize' ELSE 'protocol_upload' END AS kind,
			CASE json_extract(record_json,'$.DeferredCleanup') WHEN 'cleaned' THEN 'completed' WHEN 'already_missing' THEN 'completed' WHEN 'awaiting_replacement' THEN 'needs_verification' WHEN 'removing' THEN 'needs_verification' ELSE state END AS state,path,json_extract(record_json,'$.Protocol') AS protocol,
			coalesce(json_extract(record_json,'$.ErrorCode'),'') AS error_code,
			coalesce(json_extract(record_json,'$.CleanupError'),'') AS cleanup_error,
			json_extract(record_json,'$.ExpectedSize') AS expected_size,updated_ms,0 AS other_account,coalesce(json_extract(record_json,'$.TaskNumber'),'') AS task_number
		FROM protocol_uploads WHERE owner=?1
		ORDER BY updated_ms DESC,id DESC LIMIT 100
	),
	other_tasks AS (
		SELECT id,json_extract(request_json,'$.root_id') AS root_id,kind,state,'','',error_code,'',0,updated_ms,1,task_number
		FROM jobs WHERE owner<>?1 AND json_extract(request_json,'$.root_id') IN (SELECT value FROM admin_roots)
		UNION ALL
		SELECT id,root_id,'upload',state,'','',error_code,'',0,updated_ms,1,task_number
		FROM uploads WHERE owner<>?1 AND root_id IN (SELECT value FROM admin_roots)
		UNION ALL
		SELECT id,root_id,CASE WHEN json_extract(record_json,'$.DeferredCleanup') IS NOT NULL THEN 'upload_cleanup' WHEN json_extract(record_json,'$.Deferred') THEN 'upload_finalize' ELSE 'protocol_upload' END,
			CASE json_extract(record_json,'$.DeferredCleanup') WHEN 'cleaned' THEN 'completed' WHEN 'already_missing' THEN 'completed' WHEN 'awaiting_replacement' THEN 'needs_verification' WHEN 'removing' THEN 'needs_verification' ELSE state END,'',json_extract(record_json,'$.Protocol'),coalesce(json_extract(record_json,'$.ErrorCode'),''),
			coalesce(json_extract(record_json,'$.CleanupError'),''),0,updated_ms,1,coalesce(json_extract(record_json,'$.TaskNumber'),'')
		FROM protocol_uploads WHERE owner<>?1 AND root_id IN (SELECT value FROM admin_roots)
		ORDER BY updated_ms DESC,id DESC LIMIT 100
	)
	SELECT * FROM own_protocol UNION ALL SELECT * FROM other_tasks`, owner, string(roots))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []TaskActivity
	for rows.Next() {
		var task TaskActivity
		if err := rows.Scan(&task.ID, &task.RootID, &task.Kind, &task.State, &task.Path, &task.Protocol,
			&task.ErrorCode, &task.CleanupError, &task.ExpectedSize, &task.UpdatedMS, &task.OtherAccount, &task.TaskNumber); err != nil {
			return nil, err
		}
		result = append(result, task)
	}
	return result, rows.Err()
}

func (s *Store) ListManualMediaChecks(ctx context.Context, owner string, allowedRoots []string, includeOtherAccounts bool) ([]MediaCheck, error) {
	if len(allowedRoots) == 0 {
		return nil, nil
	}
	roots, err := json.Marshal(allowedRoots)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+mediaCheckColumns+` FROM media_checks
		WHERE kind IN ('verification','encoding') AND (owner=? OR ?)
		  AND root_id IN (SELECT value FROM json_each(?))
		ORDER BY updated_ms DESC,sequence DESC LIMIT 100`, owner, includeOtherAccounts, string(roots))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []MediaCheck
	for rows.Next() {
		task, err := scanMediaCheck(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, task)
	}
	return result, rows.Err()
}
