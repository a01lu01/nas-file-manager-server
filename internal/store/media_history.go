package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

const historyLimit = 1000

type mediaBatch struct {
	Paused     bool              `json:"paused,omitempty"`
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
	if batch.Revision != scope.RootRevision || batch.Rule != scope.BatchRevision() || batch.Since != scope.BatchSince() {
		return mediaBatch{}, nil
	}
	return batch, nil
}

func (s MediaAssessmentScope) BatchRevision() string {
	if s.ScopeRevision != "" {
		return s.ScopeRevision
	}
	return s.RuleRevision
}
func (s MediaAssessmentScope) BatchSince() int64 {
	if s.ScopeRevision != "" {
		return s.ScopeSince
	}
	return s.SinceMS
}
func (s MediaAssessmentScope) ForPath(name string) MediaAssessmentScope {
	best := s
	for _, v := range s.Variants {
		if config.InsideMedia(v.Rule.Directory, name) && config.InsideMedia(best.Rule.Directory, v.Rule.Directory) {
			best = v
		}
	}
	return best
}

type MediaEstimate struct {
	Page           int            `json:"page"`
	ManualConfirm  int            `json:"manual_confirm,omitempty"`
	EncodeCount    int            `json:"encode_count,omitempty"`
	Paused         bool           `json:"paused,omitempty"`
	Groups         map[string]int `json:"groups,omitempty"`
	Count          int            `json:"count"`
	Small          int            `json:"small"`
	Large          int            `json:"large"`
	Unconfirmed    int            `json:"unconfirmed"`
	ExcludedOutput int            `json:"excluded_output"`
	ExcludedTerm   int            `json:"excluded_term"`
	Excluded       int            `json:"excluded"`
	Bytes          int64          `json:"bytes"`
	Largest        int64          `json:"largest"`
	Truncated      bool           `json:"truncated"`
	Proof          string         `json:"proof"`
	Active         string         `json:"active,omitempty"`
	Remaining      int            `json:"remaining"`
}

// Estimate and authorize the exact same version set under a single
// transaction. No directory traversal, file reads, or owner changes.
func (s *Store) MediaHistory(ctx context.Context, scope MediaAssessmentScope, dir, action, proof string) (MediaEstimate, error) {
	return s.HistoryPage(ctx, scope, dir, action, proof, 0, false)
}

// Pick the same revision and preset for each row that a lease would use.
func historyAvailable(scope MediaAssessmentScope) (string, []any) {
	args := []any{assessmentOwner}
	if len(scope.Variants) == 0 {
		return availableObservation, append(args, scope.RuleRevision, scope.Rule.Profile.Revision)
	}
	values := map[string][2]string{}
	for _, v := range scope.Variants {
		values[v.Rule.Directory] = [2]string{v.RuleRevision, v.Rule.Profile.Revision}
	}
	data, _ := json.Marshal(values)
	sql := availableObservation
	for i, defaultValue := range []string{scope.RuleRevision, scope.Rule.Profile.Revision} {
		expr := `coalesce((SELECT json_extract(z.value,'$[` + string(rune('0'+i)) + `]') FROM json_each(?) z WHERE instr(c.path,z.key||'/')=1 ORDER BY length(z.key) DESC LIMIT 1),?)`
		if i == 0 {
			sql = strings.Replace(sql, "||':'||?)", "||':'||"+expr+")", 1)
		} else {
			sql = strings.Replace(sql, "'$.profile.revision')=?", "'$.profile.revision')="+expr, 1)
		}
		args = append(args, string(data), defaultValue)
	}
	return sql, args
}
func (s *Store) HistoryPage(ctx context.Context, scope MediaAssessmentScope, dir, action, proof string, page int, confirm bool) (MediaEstimate, error) {
	var result MediaEstimate
	if page < 0 || page > 100 {
		return result, ErrConflict
	}
	result.Page = page
	query, args := historyAvailable(scope)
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
	if action == "stop" || action == "resume" || action == "pause" {
		if len(current.Items) == 0 || currentProof != proof {
			return result, ErrConflict
		}
		if action == "stop" {
			current.Items = nil
		} else {
			if current.Paused == (action == "pause") {
				return result, ErrConflict
			}
			current.Paused = action == "pause"
			result.Paused = current.Paused
			result.Active = current.Directory
			result.Remaining = len(current.Items)
		}
		current.Generation = ID()
		stopped, _ := json.Marshal(current)
		result.Proof = config.KeyHash(string(stopped))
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
		result.Paused = current.Paused
		items, _ := json.Marshal(current.Items)
		err = tx.QueryRowContext(ctx, `SELECT count(*) FROM json_each(?) h JOIN monitor_candidates c ON h.key=c.id
 WHERE c.root_id=? AND c.revision=? AND json_extract(c.record_json,'$.MediaReady')=1 AND h.value=json_extract(c.record_json,'$.Version')
 AND (?='.' OR instr(c.path,?||'/')=1)`+query, append([]any{string(items), scope.RootID, scope.RootRevision, current.Directory, current.Directory}, args...)...).Scan(&result.Remaining)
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
	rows, err := tx.QueryContext(ctx, `SELECT c.record_json, (1=1 `+query+`), `+recordedOutput+`
 FROM monitor_candidates c WHERE c.root_id=? AND c.revision=? AND (?='.' OR instr(c.path,?||'/')=1)
 ORDER BY c.id LIMIT ? OFFSET ?`, append(args, scope.RootID, scope.RootRevision, dir, dir, historyLimit+1, page*historyLimit)...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	batch := mediaBatch{Revision: scope.RootRevision, Rule: scope.BatchRevision(), Since: scope.BatchSince(), Directory: dir, Items: map[string]string{}}
	promote := []string{}
	seen := 0
	for rows.Next() {
		seen++
		if seen > historyLimit {
			result.Truncated = true
			break
		}
		var raw string
		var available, output bool
		if err = rows.Scan(&raw, &available, &output); err != nil {
			return result, err
		}
		var item MonitorCandidate
		if err = json.Unmarshal([]byte(raw), &item); err != nil {
			return result, err
		}
		part := scope.ForPath(item.Path)
		rule := part.Rule
		reason := rule.NameExclusion(item.Path)
		if part.NoHistory || !rule.IncludesPath(item.Path) || reason != "" || output {
			if output || reason == "output" {
				result.ExcludedOutput++
			} else if reason == "term" {
				result.ExcludedTerm++
			}
			result.Excluded++
			continue
		}
		switch {
		case item.State != "awaiting_verification" || !validMediaDigest(item.Version) || item.Identity == "" || (!item.MediaReady && item.Signal != "closed" && item.Signal != "history_selected" && !item.WriteClosed):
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
			if result.Groups == nil {
				result.Groups = map[string]int{}
			}
			result.Groups[rule.Directory]++
			if item.Signal == "history_selected" {
				result.ManualConfirm++
			}
			if rule.Dispatch == "automatic" {
				result.EncodeCount++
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
	if (action != "start" && action != "start_page") || result.Proof != proof || result.Count == 0 || (result.Truncated && action != "start_page") || result.ManualConfirm > 0 && !confirm {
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

// Supplement metadata without displacing live uploads or synthesizing close events.
// Only an explicit, version-bound human confirmation may promote these candidates.
func (s *Store) AddHistoryMetadata(ctx context.Context, root string, items []MonitorCandidate, limit int) (int, int, error) {
	if len(items) == 0 {
		return 0, 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	var n int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM monitor_candidates WHERE root_id=?", root).Scan(&n); err != nil {
		return 0, 0, err
	}
	total, excluded := 0, 0
	for _, item := range items {
		if item.RootID != root || !validMediaDigest(item.Version) || item.Identity == "" || item.Signal != "history_selected" || item.MediaReady || item.WriteClosed {
			return 0, 0, ErrConflict
		}

		raw, _ := json.Marshal(item)
		var output bool
		if err = tx.QueryRowContext(ctx, `SELECT `+recordedOutput+` FROM (SELECT ? AS root_id,? AS revision,? AS path,? AS record_json) c`, root, item.Revision, item.Path, string(raw)).Scan(&output); err != nil {
			return 0, 0, err
		}
		if output {
			excluded++
			continue
		}
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO monitor_candidates(id,root_id,revision,path,updated_ms,record_json) VALUES(?,?,?,?,?,?)`, item.ID, item.RootID, item.Revision, item.Path, item.ObservedMS, string(raw))
		if err != nil {
			return 0, 0, err
		}
		count, _ := res.RowsAffected()
		total += int(count)
		if n+total > limit {
			return 0, 0, ErrQueueFull
		}
	}
	return total, excluded, tx.Commit()
}
