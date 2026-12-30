package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type indexedGallery struct {
	config.Gallery
	Scope, MonitorRevision string
}

type galleryQueueKey struct{ owner, scope string }
type galleryQueueState struct {
	number    string
	failure   string
	processed int
	remaining int
	pending   bool
	queuedAt  time.Time
	startedAt time.Time
	failedAt  time.Time
}
type galleryQueue struct {
	admission lockSet
	mu        sync.Mutex
	requests  chan galleryScan
	status    map[galleryQueueKey]galleryQueueState
}
type galleryScan struct {
	number   string
	auth     requestAuth
	gallery  indexedGallery
	dirs     map[string]bool
	sequence int64
	fullMS   int64
}

func (s *Server) indexedGalleries(auth requestAuth, id string) []indexedGallery {
	if auth.principal.Kind == "worker" {
		return nil
	}
	var items []indexedGallery
	for _, g := range s.config.Galleries {
		if id != "" && g.ID != id || !s.active(auth, g.RootID, "list") || !s.active(auth, g.RootID, "read") {
			continue
		}
		root, ok := s.definition(g.RootID)
		if !ok {
			continue
		}
		body, _ := json.Marshal(root)
		scope := config.KeyHash(g.ID + "\x00" + g.Directory + "\x00" + string(body))
		entry := indexedGallery{Gallery: g, Scope: scope}
		if s.monitor != nil {
			if state, ok := s.monitor.Status(g.RootID); ok {
				entry.MonitorRevision = state.Revision
			}
		}
		items = append(items, entry)
	}
	return items
}

func (s *Server) queueGallery(ctx context.Context, auth requestAuth, g indexedGallery, force bool) (string, error) {
	q := &s.galleryQueue
	key := galleryQueueKey{auth.principal.ID, g.Scope}
	// Serialize planning for one reader and scope, not the network scan.
	// Otherwise two readers of the same checkpoint can both enqueue when
	// the first (small) scan finishes before the second producer rechecks.
	unlock, err := q.admission.acquire(ctx, key.owner+"\x00"+key.scope)
	if err != nil {
		return "", err
	}
	defer unlock()
	q.mu.Lock()
	previous := q.status[key]
	q.mu.Unlock()
	if previous.pending {
		return "scanning", nil
	}
	if !force && !previous.failedAt.IsZero() && time.Since(previous.failedAt) < time.Minute {
		if previous.failure == "permission_denied" {
			return "permission_denied", nil
		}
		return "failed", nil
	}
	index, err := s.store.GalleryIndex(ctx, key.owner, key.scope)
	if err != nil {
		return "", err
	}
	task, err := s.planGalleryScan(ctx, g, index, force, time.Now())
	if err != nil {
		return "", err
	}
	if len(task.dirs) == 0 {
		return "ready", nil
	}
	task.auth = auth
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.status[key].pending {
		return "scanning", nil
	}
	for old, value := range q.status {
		if !value.pending && time.Since(value.failedAt) >= time.Minute {
			delete(q.status, old)
		}
	}
	if len(q.status) >= 128 || len(q.requests) >= cap(q.requests) {
		return "waiting", nil
	}
	now := time.Now()
	task.number, err = s.store.NewScanNumber(ctx, now.UnixMilli())
	if err != nil {
		return "", err
	}
	q.status[key] = galleryQueueState{number: task.number, pending: true, queuedAt: now}
	q.requests <- task // All producers hold q.mu and the bounded channel has a slot.
	return "scanning", nil
}

// Reconcile on access. The full-scan deadline is independent of incremental
// updates, so a busy sibling cannot indefinitely mask a missed file event.
func (s *Server) planGalleryScan(ctx context.Context, g indexedGallery, index store.GalleryCheckpoint, force bool, now time.Time) (galleryScan, error) {
	task := galleryScan{gallery: g, sequence: index.Sequence, fullMS: index.FullMS, dirs: make(map[string]bool)}
	directory := path.Clean(g.Directory)
	interval := 10 * time.Minute
	if g.MonitorRevision != "" {
		interval = 6 * time.Hour
	}
	full := force || index.UpdatedMS == 0 || index.MonitorRevision != g.MonitorRevision || index.FullMS == 0 || index.FullMS > now.UnixMilli() || now.Sub(time.UnixMilli(index.FullMS)) >= interval
	if g.MonitorRevision != "" {
		changes, err := s.store.GalleryMonitorChanges(ctx, g.RootID, g.MonitorRevision, directory, index.Sequence, 101)
		if err != nil {
			return task, err
		}
		if len(changes) > 0 {
			task.sequence = changes[0].Sequence
		}
		full = full || len(changes) > 100
		for _, event := range changes {
			if event.Kind == "gap" {
				full = true
				break
			}
			for _, name := range []string{event.OldPath, event.NewPath} {
				if name == "" {
					continue
				}
				if name == directory || strings.HasPrefix(directory, name+"/") {
					full = true
					break
				}
				rel := name
				if directory != "." {
					var ok bool
					rel, ok = strings.CutPrefix(name, directory+"/")
					if !ok {
						continue
					}
				}
				if !event.Directory {
					rel = path.Dir(rel)
				}
				task.dirs[rel] = task.dirs[rel] || event.Directory
			}
		}
	}
	if full {
		task.dirs = map[string]bool{".": true}
	} else {
		// A directory move and each of its children can be reported together.
		for dir := range task.dirs {
			for parent := path.Dir(dir); parent != dir; parent = path.Dir(parent) {
				if task.dirs[parent] {
					delete(task.dirs, dir)
					break
				}
				if parent == "." {
					break
				}
			}
		}
	}
	return task, nil
}

func (s *Server) galleryScanLoop() {
	for {
		select {
		case <-s.jobContext.Done():
			return
		case job := <-s.galleryQueue.requests:
			key := galleryQueueKey{job.auth.principal.ID, job.gallery.Scope}
			s.galleryQueue.mu.Lock()
			status := s.galleryQueue.status[key]
			status.startedAt = time.Now()
			s.galleryQueue.status[key] = status
			s.galleryQueue.mu.Unlock()
			err := s.scanGallery(s.jobContext, job)
			s.galleryQueue.mu.Lock()
			if err == nil {
				delete(s.galleryQueue.status, key)
			} else {
				failed := s.galleryQueue.status[key]
				failed.pending = false
				failed.failure = files.Code(err)
				failed.failedAt = time.Now()
				s.galleryQueue.status[key] = failed
			}
			s.galleryQueue.mu.Unlock()
		}
	}
}

func (s *Server) scanGallery(ctx context.Context, job galleryScan) error {
	owner, g := job.auth.principal.ID, job.gallery
	scan := store.ID()
	missing := make(map[string]bool)
	key := galleryQueueKey{owner, g.Scope}
	remaining := len(job.dirs)
	batch := make([]store.GalleryAlbum, 0, 24)
	flush := func() error {
		if err := s.store.SaveGalleryAlbums(ctx, owner, scan, batch); err != nil {
			return err
		}
		batch = batch[:0]
		return nil
	}
	for dir, recursive := range job.dirs {
		next := []string{dir}
		for len(next) > 0 {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !sharePathAllowed(g.Directory) || !s.active(job.auth, g.RootID, "list") || !s.active(job.auth, g.RootID, "read") {
				return fs.ErrPermission
			}
			relative := next[len(next)-1]
			next = next[:len(next)-1]
			if _, err := files.Path(relative, true); err != nil || !sharePathAllowed(path.Join(g.Directory, relative)) {
				continue
			}
			album, children, err := s.scanGalleryDirectory(ctx, job, relative, recursive)
			remaining += len(children) - 1
			s.galleryQueue.mu.Lock()
			status := s.galleryQueue.status[key]
			status.processed++
			status.remaining = remaining
			s.galleryQueue.status[key] = status
			s.galleryQueue.mu.Unlock()
			if relative != "." && err != nil && (files.Code(err) == "not_found" || files.Code(err) == "permission_denied") {
				missing[relative] = true
				continue
			}
			if err != nil {
				return err
			}
			next = append(next, children...)
			if album.Pages > 0 {
				batch = append(batch, album)
				if len(batch) == cap(batch) {
					if err := flush(); err != nil {
						return err
					}
				}
			}
		}
	}
	if err := flush(); err != nil {
		return err
	}
	for relative := range missing {
		if err := s.store.ReconcileGalleryDirectory(ctx, owner, g.Scope, relative, scan, true); err != nil {
			return err
		}
	}
	for dir, recursive := range job.dirs {
		if err := s.store.ReconcileGalleryDirectory(ctx, owner, g.Scope, dir, scan, recursive); err != nil {
			return err
		}
	}
	now := time.Now().UnixMilli()
	if job.dirs["."] {
		job.fullMS = now
	}
	return s.store.CompleteGalleryIndex(ctx, owner, g.Scope, store.GalleryCheckpoint{Sequence: job.sequence, UpdatedMS: now, Number: job.number, FullMS: job.fullMS, MonitorRevision: g.MonitorRevision})
}

func (s *Server) scanGalleryDirectory(ctx context.Context, job galleryScan, relative string, recursive bool) (store.GalleryAlbum, []string, error) {
	g := job.gallery
	deadline, cancel := files.Deadline(ctx)
	defer cancel()
	root, release, err := s.openRoot(deadline, job.auth.principal, g.RootID)
	if err != nil {
		return store.GalleryAlbum{}, nil, err
	}
	defer release()
	name := path.Join(g.Directory, relative)
	info, err := root.Stat(name)
	if err != nil {
		return store.GalleryAlbum{}, nil, err
	}
	id := info.Identity
	if id == "" {
		id = name
	}
	label := path.Base(name)
	if relative == "." {
		label = g.Label
	}
	album := store.GalleryAlbum{ID: config.KeyHash(g.Scope + "\x00" + root.Revision + "\x00" + id)[:32],
		Gallery: g.ID, Scope: g.Scope, Directory: relative, Name: label, NameOrder: galleryNameOrder(label),
		AddedMS: time.Now().UnixMilli(), ModifiedMS: info.ModifiedMS}
	var children []string
	err = root.VisitDirectory(deadline, name, func(name string, dir bool) bool {
		return sharePathAllowed(name) && (dir && recursive || !dir && galleryImage(name))
	}, func(entries []files.Info) {
		for _, item := range entries {
			if item.Directory {
				children = append(children, path.Join(relative, item.Name))
				continue
			}
			album.Pages++
			// Prefer a cover the standalone server can render. The reading
			// list still includes every supported original in natural order.
			canRender, hasCover := galleryCoverSupported(item.Name), galleryCoverSupported(album.Cover)
			if album.Cover == "" || canRender && !hasCover || canRender == hasCover && files.CompareNatural(item.Name, album.Cover) < 0 {
				album.Cover = item.Name
				album.CoverRevision = item.Version
			}
			album.ModifiedMS = max(album.ModifiedMS, item.ModifiedMS)
		}
	})
	return album, children, err
}

func galleryNameOrder(name string) string {
	text := strings.ToLower(name)
	var key strings.Builder
	for start := 0; start < len(text); {
		ch := text[start]
		if ch < '0' || ch > '9' {
			key.WriteByte(ch)
			start++
			continue
		}
		end := start + 1
		for end < len(text) && text[end] >= '0' && text[end] <= '9' {
			end++
		}
		digits := strings.TrimLeft(text[start:end], "0")
		fmt.Fprintf(&key, "0%06d%s/%06d", len(digits), digits, end-start)
		start = end
	}
	return key.String()
}

type galleryPageCursor struct {
	store.GalleryCursor
	Filter string
}

func (s *Server) galleryAlbums(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	order := store.GalleryOrder{Sort: q.Get("sort"), Descending: q.Get("direction") == "desc", Favorites: q.Get("favorite") == "1"}
	if order.Sort == "" {
		order.Sort = "name"
	}
	switch order.Sort {
	case "name", "added", "updated", "recent", "progress":
	default:
		fail(w, r, "invalid_request")
		return
	}
	if value := q.Get("direction"); value != "" && value != "asc" && value != "desc" {
		fail(w, r, "invalid_request")
		return
	}
	filter := fmt.Sprintf("%s:%s:%t:%t", q.Get("gallery"), order.Sort, order.Descending, order.Favorites)
	if after := q.Get("after"); after != "" {
		var cursor galleryPageCursor
		data, err := base64.RawURLEncoding.DecodeString(after)
		if err != nil || len(data) > 8192 || json.Unmarshal(data, &cursor) != nil || cursor.Filter != filter || !validVideoToken(cursor.ID, 32) {
			fail(w, r, "invalid_request")
			return
		}
		order.AfterID, order.Text, order.Number = cursor.ID, cursor.Text, cursor.Number
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	galleries := s.indexedGalleries(auth, q.Get("gallery"))
	scopes := make([]string, 0, len(galleries))
	byScope := make(map[string]indexedGallery, len(galleries))
	statuses := make(map[string]string, len(galleries))
	for _, g := range galleries {
		scopes = append(scopes, g.Scope)
		byScope[g.Scope] = g
		status, err := s.queueGallery(ctx, auth, g, false)
		if err != nil {
			status = "failed"
		}
		statuses[g.ID] = status
	}
	albums, cursor, more, err := s.store.ListGalleryAlbums(ctx, auth.principal.ID, scopes, order, 24)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	// Verify only this page under the requesting NAS identity.
	type albumView struct {
		store.GalleryAlbum
		CoverThumbnail string `json:"cover_thumbnail,omitempty"`
	}
	visible := make([]albumView, 0, len(albums))
	for _, album := range albums {
		g := byScope[album.Scope]
		if s.canOpenAlbum(ctx, auth, g, album.Directory) {
			view := albumView{GalleryAlbum: album}
			if galleryCoverSupported(album.Cover) {
				view.CoverThumbnail = s.shareRoute("/api/v1/galleries/" + g.ID + "/albums/" + album.ID + "/cover")
			}
			visible = append(visible, view)
		}
	}
	if ctx.Err() != nil {
		fail(w, r, files.Code(ctx.Err()))
		return
	}
	next := ""
	if more {
		data, _ := json.Marshal(galleryPageCursor{GalleryCursor: cursor, Filter: filter})
		next = base64.RawURLEncoding.EncodeToString(data)
	}
	send(w, http.StatusOK, map[string]any{"items": visible, "next_after": next, "statuses": statuses})
}

func (s *Server) canOpenAlbum(ctx context.Context, auth requestAuth, g indexedGallery, relative string) bool {
	if !s.active(auth, g.RootID, "list") || !s.active(auth, g.RootID, "read") {
		return false
	}
	name := path.Join(g.Directory, relative)
	root, release, err := s.openRoot(ctx, auth.principal, g.RootID)
	if err != nil {
		return false
	}
	defer release()
	if err := root.Check(name); err != nil {
		return false
	}
	handle, err := root.FS.Open(name)
	if err != nil {
		return false
	}
	defer handle.Close()
	_, err = handle.ReadDir(1)
	return err == nil || errors.Is(err, io.EOF)
}

func (s *Server) requestGalleryScan(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	items := s.indexedGalleries(auth, r.PathValue("id"))
	if len(items) != 1 {
		fail(w, r, "not_found")
		return
	}
	state, err := s.queueGallery(r.Context(), auth, items[0], true)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	send(w, http.StatusAccepted, map[string]string{"state": state})
}

func (s *Server) saveGalleryReading(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	var input struct {
		Favorite *bool  `json:"favorite,omitempty"`
		Page     *int   `json:"page,omitempty"`
		Image    string `json:"image,omitempty"`
		BaseRead *int64 `json:"base_read_ms,omitempty"`
	}
	if !decode(w, r, &input) {
		return
	}
	id := r.PathValue("album")
	if !validVideoToken(id, 32) || input.Page == nil && (input.Favorite == nil || input.Image != "" || input.BaseRead != nil) ||
		input.BaseRead != nil && *input.BaseRead < 0 ||
		input.Page != nil && (*input.Page < 1 || path.Base(input.Image) != input.Image || !galleryImage(input.Image) || !sharePathAllowed(input.Image)) {
		fail(w, r, "invalid_request")
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	items := s.indexedGalleries(auth, r.PathValue("id"))
	if len(items) != 1 {
		fail(w, r, "not_found")
		return
	}
	g := items[0]
	album, err := s.store.GalleryAlbum(ctx, auth.principal.ID, g.Scope, id)
	if err != nil || !s.canOpenAlbum(ctx, auth, g, album.Directory) {
		fail(w, r, "not_found")
		return
	}
	if input.Page != nil && *input.Page > album.Pages {
		fail(w, r, "precondition_failed")
		return
	}
	reading, saved, err := s.store.SetGalleryReading(ctx, auth.principal.ID, g.Scope, id, input.Favorite, input.Page, input.Image, input.BaseRead, time.Now().UnixMilli())
	if err != nil {
		videoStoreFailure(w, r, err)
		return
	}
	result := map[string]any{"saved": saved, "reading": reading}
	if !saved {
		result["error"] = map[string]string{"code": "gallery_progress_conflict"}
		send(w, http.StatusConflict, result)
		return
	}
	send(w, http.StatusOK, result)
}
