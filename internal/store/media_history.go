package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

const historyLimit = 1000

type mediaBatch struct {
	Generation string            `json:"generation"`
	Revision   string            `json:"revision"`
	Rule       string            `json:"rule"`
	Since      int64             `json:"since"`
	Directory  string            `json:"directory"`
	Items      map[string]string `json:"items"`
}

func historyKey(root string) string { return "media_batch/" + root }
func historyFor(ctx context.Context, tx *sql.Tx, scope MediaAssessmentScope) (batch mediaBatch, err error) {
	var raw string
	err = tx.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key=?", historyKey(scope.RootID)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return batch, nil
	}
	if err != nil {
		return batch, err
	}
	if err = json.Unmarshal([]byte(raw), &batch); err != nil {
		return batch, err
	}
	if batch.Revision != scope.RootRevision || batch.Rule != scope.RuleRevision || batch.Since != scope.SinceMS {
		return mediaBatch{}, nil
	}
	return batch, nil
}

type MediaEstimate struct {
	Count       int    `json:"count"`
	Small       int    `json:"small"`
	Large       int    `json:"large"`
	Unconfirmed int    `json:"unconfirmed"`
	Excluded    int    `json:"excluded"`
	Bytes       int64  `json:"bytes"`
	Largest     int64  `json:"largest"`
	Truncated   bool   `json:"truncated"`
	Proof       string `json:"proof"`
	Active      string `json:"active,omitempty"`
	Remaining   int    `json:"remaining"`
}

// Estimate and authorize the exact same version set under a single
// transaction. No directory traversal, file reads, or owner changes.
func (s *Store) MediaHistory(ctx context.Context, scope MediaAssessmentScope, dir, action, proof string) (MediaEstimate, error) {
	var result MediaEstimate
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	current, err := historyFor(ctx, tx, scope)
	if err != nil {
		return result, err
	}
	currentJSON, _ := json.Marshal(current)
	currentProof := config.KeyHash(string(currentJSON))
	if action == "stop" {
		if len(current.Items) == 0 || currentProof != proof {
			return result, ErrConflict
		}
		current.Items = nil
		current.Generation = ID()
		stopped, _ := json.Marshal(current)
		if _, err = tx.ExecContext(ctx, "UPDATE metadata SET value=? WHERE key=?", string(stopped), historyKey(scope.RootID)); err != nil {
			return result, err
		}
		return result, tx.Commit()
	}
	rule := scope.Rule
	if rule.Directory != "." && dir != rule.Directory && !rule.IncludesPath(dir+"/sample.mov") {
		return result, ErrConflict
	}
	if len(current.Items) > 0 {
		result.Active = current.Directory
		items, _ := json.Marshal(current.Items)
		err = tx.QueryRowContext(ctx, `SELECT count(*) FROM json_each(?) h JOIN monitor_candidates c ON h.key=c.id
 WHERE c.root_id=? AND c.revision=? AND json_extract(c.record_json,'$.MediaReady')=1 AND h.value=json_extract(c.record_json,'$.Version')
 AND (?='.' OR instr(c.path,?||'/')=1)`+availableObservation, string(items), scope.RootID, scope.RootRevision, current.Directory, current.Directory, assessmentOwner, scope.RuleRevision, rule.Profile.Revision).Scan(&result.Remaining)
		if err != nil {
			return result, err
		}
		if result.Remaining > 0 {
			if action != "preview" {
				return result, ErrConflict
			}
			result.Proof = currentProof
			return result, nil
		}
		result.Active = ""
	}
	rows, err := tx.QueryContext(ctx, `SELECT c.record_json, (1=1 `+availableObservation+`)
 FROM monitor_candidates c WHERE c.root_id=? AND c.revision=? AND (?='.' OR instr(c.path,?||'/')=1)
 ORDER BY c.updated_ms DESC,c.id DESC LIMIT ?`, assessmentOwner, scope.RuleRevision, rule.Profile.Revision, scope.RootID, scope.RootRevision, dir, dir, historyLimit+1)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	batch := mediaBatch{Revision: scope.RootRevision, Rule: scope.RuleRevision, Since: scope.SinceMS, Directory: dir, Items: map[string]string{}}
	promote := []string{}
	seen := 0
	for rows.Next() {
		seen++
		if seen > historyLimit {
			result.Truncated = true
			break
		}
		var raw string
		var available bool
		if err = rows.Scan(&raw, &available); err != nil {
			return result, err
		}
		var item MonitorCandidate
		if err = json.Unmarshal([]byte(raw), &item); err != nil {
			return result, err
		}
		if !rule.IncludesPath(item.Path) {
			continue
		}
		switch {
		case item.State != "awaiting_verification" || !validMediaDigest(item.Version) || item.Identity == "" || (!item.MediaReady && item.Signal != "closed" && !item.WriteClosed):
			result.Unconfirmed++
		case item.SizeBytes < rule.MinBytes:
			result.Small++
		case rule.MaxBytes != 0 && item.SizeBytes > rule.MaxBytes:
			result.Large++
		case !available:
			result.Excluded++
		default:
			if !item.MediaReady {
				promote = append(promote, item.ID)
			}
			result.Count++
			result.Bytes += item.SizeBytes
			result.Largest = max(result.Largest, item.SizeBytes)
			batch.Items[item.ID] = item.Version
		}
	}
	if err = rows.Err(); err != nil {
		return result, err
	}
	rows.Close()
	data, _ := json.Marshal(batch)
	result.Proof = config.KeyHash(scope.RootID + "/" + currentProof + "/" + string(data))
	if action == "preview" {
		return result, nil
	}
	if action != "start" || result.Proof != proof || result.Count == 0 || result.Truncated {
		return result, ErrConflict
	}
	// Older builds stored the durable close signal but omitted MediaReady
	// outside the previous size filter. Promote only the approved versions.
	for _, id := range promote {
		if _, err = tx.ExecContext(ctx, `UPDATE monitor_candidates SET record_json=json_set(record_json,'$.MediaReady',json('true')) WHERE id=?`, id); err != nil {
			return result, err
		}
	}
	batch.Generation = ID()
	data, _ = json.Marshal(batch)
	if _, err = tx.ExecContext(ctx, `INSERT INTO metadata(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, historyKey(scope.RootID), string(data)); err != nil {
		return result, err
	}
	result.Active = dir
	result.Remaining = result.Count
	result.Proof = config.KeyHash(string(data))
	return result, tx.Commit()
}
