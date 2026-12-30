package server

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type fileFilter struct{ keyword, kind string }

func requestedFilter(r *http.Request) (fileFilter, bool) {
	q := r.URL.Query()
	f := fileFilter{strings.ToLower(q.Get("q")), q.Get("type")}
	return f, len(q["q"]) <= 1 && len(q["type"]) <= 1 && len(q.Get("q")) <= 255 && utf8.ValidString(q.Get("q")) && (f.kind == "" || f.kind == "file" || f.kind == "directory")
}
func (f fileFilter) matches(name string, directory bool) bool {
	return (f.kind == "" || (f.kind == "directory") == directory) && (f.keyword == "" || strings.Contains(strings.ToLower(name), f.keyword))
}

type treeScope struct {
	owner, key, root, revision, base string
	filter                           fileFilter
}
type treeItem struct {
	files.Info
	Path string `json:"path"`
}
type treeCursor struct {
	scope   treeScope
	pending []treeItem
	bytes   int
	dir     files.File
	current treeItem
	timer   *time.Timer
}
type treeCursors struct {
	mu     sync.Mutex
	active map[string]*treeCursor
}

func (c *treeCursor) close() {
	if c.dir != nil {
		c.dir.Close()
		c.dir = nil
	}
}
func (t *treeCursors) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for id, c := range t.active {
		c.timer.Stop()
		c.close()
		delete(t.active, id)
	}
}

// Store at most one local directory handle per idle cursor. A cursor is
// consumed once and cannot be resumed with another credential or query.
func (t *treeCursors) put(c *treeCursor) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.active) >= 8 {
		return ""
	}
	if t.active == nil {
		t.active = map[string]*treeCursor{}
	}
	id := store.ID()
	c.timer = time.AfterFunc(90*time.Second, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.active[id] == c {
			delete(t.active, id)
			c.close()
		}
	})
	t.active[id] = c
	return id
}
func (t *treeCursors) take(id string, scope treeScope) *treeCursor {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.active[id]
	if c == nil || c.scope != scope {
		return nil
	}
	delete(t.active, id)
	c.timer.Stop()
	return c
}

func (c *treeCursor) push(item treeItem) error {
	if len(c.pending) >= 4096 || c.bytes+len(item.Path) > 1<<20 {
		return errTreeLimit
	}
	c.pending = append(c.pending, item)
	c.bytes += len(item.Path)
	return nil
}

var errTreeLimit = errors.New("tree too large")

func treeError(e error) string {
	if errors.Is(e, errTreeLimit) {
		return "too_large"
	}
	return files.Code(e)
}
func visibleTreeItem(name string) bool {
	return name == "." || safeWatchDirectory(name) && !strings.HasSuffix(strings.ToLower(name), ".uploading")
}
func (c *treeCursor) more() bool { return c.dir != nil || len(c.pending) > 0 }
func treeUnchanged(root *files.Root, item treeItem) error {
	now, e := root.Stat(item.Path)
	if e != nil {
		return e
	}
	if now.Version != item.Version {
		return files.ErrChanged
	}
	return nil
}

// Count physical entries, including filtered names and empty directories.
// Walk only the current directory while it is open, keeping no ancestor FDs.
func (c *treeCursor) scan(ctx context.Context, root *files.Root, budget, limit int, authorized func() bool) ([]treeItem, int, error) {
	found := make([]treeItem, 0, min(limit, 100))
	scanned := 0
	for scanned < budget && len(found) < limit && c.more() {
		if e := ctx.Err(); e != nil {
			return nil, scanned, e
		}
		if !authorized() {
			return nil, scanned, os.ErrPermission
		}
		if c.dir == nil {
			i := len(c.pending) - 1
			c.current = c.pending[i]
			c.pending[i] = treeItem{}
			c.pending = c.pending[:i]
			c.bytes -= len(c.current.Path)
			if e := treeUnchanged(root, c.current); e != nil {
				return nil, scanned, e
			}
			file, info, e := root.OpenDirectoryNoFollow(c.current.Path)
			if e != nil {
				return nil, scanned, e
			}
			c.dir = file
			scanned++
			if info.Version != c.current.Version {
				return nil, scanned, files.ErrChanged
			}
			if scanned >= budget {
				break
			}
		}
		if e := treeUnchanged(root, c.current); e != nil {
			return nil, scanned, e
		}
		entries, readErr := c.dir.ReadDir(min(128, budget-scanned, limit-len(found)))
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return nil, scanned, readErr
		}
		scanned += len(entries)
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink != 0 || !visibleTreeItem(entry.Name()) {
				continue
			}
			child := path.Join(c.current.Path, entry.Name())
			if len(child) > 4096 || strings.Count(child, "/") > 128 {
				return nil, scanned, errTreeLimit
			}
			info, e := root.Stat(child)
			if errors.Is(e, files.ErrUnsupported) {
				continue
			}
			if e != nil {
				return nil, scanned, e
			}
			item := treeItem{info, child}
			if info.Directory {
				if e := c.push(item); e != nil {
					return nil, scanned, e
				}
			}
			if c.scope.filter.matches(info.Name, info.Directory) {
				found = append(found, item)
			}
		}
		if e := treeUnchanged(root, c.current); e != nil {
			return nil, scanned, e
		}
		if len(entries) == 0 || readErr != nil {
			c.close()
		}
	}
	if !authorized() {
		return nil, scanned, os.ErrPermission
	}
	return found, scanned, ctx.Err()
}
func (s *Server) oaTree(w http.ResponseWriter, r *http.Request) {
	archive := strings.HasSuffix(r.URL.Path, "/archive")
	root, auth, release, ok := s.authorizedRoot(w, r, "list")
	if !ok {
		return
	}
	defer release()
	authorized := func() bool {
		return auth.usesApplicationKey() && s.active(auth, root.Config.ID, "list") && (!archive || s.active(auth, root.Config.ID, "read"))
	}
	if !authorized() || root.Remote {
		fail(w, r, "permission_denied")
		return
	}
	base, ok := requestPath(w, r, !archive)
	if !ok {
		return
	}
	if !visibleTreeItem(base) {
		fail(w, r, "invalid_path")
		return
	}
	q := r.URL.Query()
	filter, ok := requestedFilter(r)
	if !ok || archive && (filter != (fileFilter{}) || q.Has("cursor") || q.Has("limit")) {
		fail(w, r, "invalid_request")
		return
	}
	limit := 100
	if q.Has("limit") {
		n, e := strconv.Atoi(q.Get("limit"))
		if e != nil || n < 1 || n > 200 {
			fail(w, r, "invalid_request")
			return
		}
		limit = n
	}
	if !s.oaTreeIO.TryLock() {
		fail(w, r, "queue_full")
		return
	}
	defer s.oaTreeIO.Unlock()
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	scope := treeScope{auth.principal.ID, auth.principal.KeySHA256, root.Config.ID, root.Revision, base, filter}
	c := &treeCursor{scope: scope}
	if id := q.Get("cursor"); id != "" {
		c = s.oaTrees.take(id, scope)
		if c == nil {
			fail(w, r, "precondition_failed")
			return
		}
	} else {
		info, e := root.Stat(base)
		if e != nil {
			fail(w, r, files.Code(e))
			return
		}
		if !info.Directory {
			fail(w, r, "invalid_path")
			return
		}
		if c.push(treeItem{info, base}) != nil {
			fail(w, r, "too_large")
			return
		}
	}
	keep := false
	defer func() {
		if !keep {
			c.close()
		}
	}()
	if archive {
		setCallStage(r, "archive")
		items, _, e := c.scan(ctx, root, 20000, 4097, authorized)
		if e != nil {
			fail(w, r, treeError(e))
			return
		}
		if len(items) > 4096 || c.more() {
			fail(w, r, "too_large")
			return
		}
		streamTreeZip(w, r, root, items, base, authorized)
		return
	}
	setCallStage(r, "search")
	items, scanned, e := c.scan(ctx, root, 1024, limit, authorized)
	if e != nil {
		fail(w, r, treeError(e))
		return
	}
	next := ""
	if c.more() {
		next = s.oaTrees.put(c)
		if next == "" {
			fail(w, r, "queue_full")
			return
		}
		keep = true
	}
	send(w, 200, map[string]any{"items": items, "scanned": scanned, "next_cursor": next, "more": next != ""})
}

func streamTreeZip(w http.ResponseWriter, r *http.Request, root *files.Root, items []treeItem, base string, allowed func() bool) {
	var total int64
	for _, item := range items {
		if !item.Directory {
			if item.Size < 0 || item.Size > (2<<30)-total {
				fail(w, r, "too_large")
				return
			}
			total += item.Size
		}
		if strings.Contains(item.Path, ":") {
			fail(w, r, "invalid_path")
			return
		}
	}
	if !allowed() {
		fail(w, r, "permission_denied")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="documents.zip"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Trailer", "X-NFM-Archive-Status")
	w.WriteHeader(200)
	// No central directory is written on failure. Even a proxy dropping
	// trailers cannot turn a truncated download into a valid archive.
	w.Header().Set("X-NFM-Archive-Status", "incomplete")
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
	defer cancel()
	out := zip.NewWriter(w)
	buf := make([]byte, 128<<10)
	for _, item := range items {
		if ctx.Err() != nil || !allowed() || treeUnchanged(root, item) != nil {
			return
		}
		name := strings.TrimPrefix(item.Path, base+"/")
		if item.Directory {
			name += "/"
		}
		part, e := out.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: time.UnixMilli(item.ModifiedMS)})
		if e != nil {
			return
		}
		if !item.Directory && writeZipFile(ctx, root, item, part, buf, allowed) != nil {
			return
		}
	}
	if !allowed() || ctx.Err() != nil || out.Close() != nil {
		return
	}
	w.Header().Set("X-NFM-Archive-Status", "complete")
}
func writeZipFile(ctx context.Context, root *files.Root, item treeItem, out io.Writer, buf []byte, allowed func() bool) error {
	f, info, e := root.OpenRegular(item.Path)
	if e != nil {
		return e
	}
	defer f.Close()
	if info.Version != item.Version {
		return files.ErrChanged
	}
	for left := item.Size; left > 0; {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !allowed() {
			return os.ErrPermission
		}
		n, e := io.CopyBuffer(out, io.LimitReader(f, min(left, int64(len(buf)))), buf)
		if e != nil {
			return e
		}
		if n == 0 {
			return io.ErrUnexpectedEOF
		}
		left -= n
	}
	if e := files.Changed(info, f); e != nil {
		return e
	}
	return treeUnchanged(root, item)
}
