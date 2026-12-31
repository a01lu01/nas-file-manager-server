package main

import (
	"encoding/json"
	"io"
	"net/http"
	"time"
)

type historyRef struct {
	Key      string `json:"key"`
	Ended    int64  `json:"ended"`
	Reviewed int64  `json:"reviewed,omitempty"`
}
type historyEdit struct {
	Action string       `json:"action"`
	Rows   []historyRef `json:"rows"`
}

func (b *activityBoard) pendingKeys() (map[string]bool, error) {
	root := b.checkpoints
	if root == nil {
		root = b.root
	}
	keys := map[string]bool{}
	for _, file := range []string{"active.json", "active-2.json"} {
		var a activeCheck
		if ok, err := readState(root, file, &a); err != nil {
			return nil, err
		} else if ok {
			keys[historyKey(a.Task.Check.ID, a.Task.AttemptID)] = true
		}
	}
	return keys, nil
}

// Serialize with background snapshots, including their disk writes. A replay
// of the same attempt replaces its previous row and invalidates the dialog.
func (b *activityBoard) editHistory(w http.ResponseWriter, r *http.Request) {
	var edit historyEdit
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768))
	d.DisallowUnknownFields()
	if d.Decode(&edit) != nil || d.Decode(&struct{}{}) != io.EOF || len(edit.Rows) == 0 || len(edit.Rows) > historyLimit ||
		edit.Action != "delete" && (len(edit.Rows) != 1 || edit.Action != "review" && edit.Action != "undo") {
		deny(w, 400, "invalid")
		return
	}
	if b == nil {
		deny(w, 503, "history_storage")
		return
	}
	if err := b.applyEdit(edit); err != nil {
		deny(w, 409, safeReason(err))
		return
	}
	respond(w, 200, map[string]bool{"ok": true})
}
func (b *activityBoard) applyEdit(edit historyEdit) error {
	b.diskMu.Lock()
	defer b.diskMu.Unlock()
	b.mu.Lock()
	defer b.mu.Unlock()
	pending, err := b.pendingKeys()
	if err != nil || b.diskError {
		return fault("history_storage")
	}
	for _, a := range b.running {
		pending[a.row.Key] = true
	}
	selected := make(map[string]historyRef, len(edit.Rows))
	for _, ref := range edit.Rows {
		if !hexToken(ref.Key, 32) || pending[ref.Key] || selected[ref.Key].Key != "" {
			return fault("history_changed")
		}
		selected[ref.Key] = ref
	}
	next := make([]activity, 0, len(b.history))
	for _, a := range b.history {
		if ref, ok := selected[a.Key]; ok {
			if a.Ended != ref.Ended || a.Reviewed != ref.Reviewed || a.State == "running" {
				return fault("history_changed")
			}
			delete(selected, a.Key)
			if edit.Action == "delete" {
				continue
			}
			if !isAttentionState(a.State) || (edit.Action == "undo") != (a.Reviewed > 0) {
				return fault("history_changed")
			}
			a.Reviewed = time.Now().UnixMilli()
			if edit.Action == "undo" {
				a.Reviewed = 0
			}
		}
		next = append(next, a)
	}
	if len(selected) != 0 {
		return fault("history_changed")
	}
	if err := writeState(b.root, historyFile, next); err != nil {
		b.diskError = true
		return fault("history_storage")
	}
	b.history = next
	return nil
}
