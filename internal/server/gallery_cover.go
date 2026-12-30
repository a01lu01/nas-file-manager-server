package server

import (
	"bytes"
	"container/list"
	"context"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
)

const (
	galleryCoverInputLimit = 8 << 20
	galleryCoverPixelLimit = 12_000_000
	galleryCoverCacheLimit = 12 << 20
)

type galleryCoverItem struct {
	key string
	jpg []byte
}

type galleryCoverCache struct {
	once       sync.Once
	slot       chan struct{}
	mu         sync.Mutex
	lru        list.List
	entries    map[string]*list.Element
	resident   int
	generation uint64
}

func (c *galleryCoverCache) cached(key string) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[key]
	if entry == nil {
		return nil
	}
	c.lru.MoveToFront(entry)
	return entry.Value.(galleryCoverItem).jpg
}

func (c *galleryCoverCache) thumbnail(ctx context.Context, key string, file files.File, size, length int) ([]byte, error) {
	if value := c.cached(key); value != nil {
		return value, nil
	}
	c.once.Do(func() { c.slot = make(chan struct{}, 1) })
	select {
	case c.slot <- struct{}{}:
		defer func() { <-c.slot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// The slot also coalesces concurrent requests for the same source.
	if value := c.cached(key); value != nil {
		return value, nil
	}
	buffer, err := io.ReadAll(io.LimitReader(file, int64(length)+1))
	if err != nil {
		return nil, err
	}
	if len(buffer) != length {
		return nil, files.ErrChanged
	}
	value, err := encodeGalleryCover(ctx, buffer, size)
	if err != nil {
		return nil, err
	}
	return value, nil
}

func (c *galleryCoverCache) epoch() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.generation
}

func (c *galleryCoverCache) remember(key string, jpg []byte, generation uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if generation != c.generation {
		return
	}
	if c.entries == nil {
		c.entries = make(map[string]*list.Element)
	}
	if c.entries[key] != nil {
		return
	}
	for c.resident+len(jpg) > galleryCoverCacheLimit {
		back := c.lru.Back()
		if back == nil {
			return
		}
		old := back.Value.(galleryCoverItem)
		c.resident -= len(old.jpg)
		delete(c.entries, old.key)
		c.lru.Remove(back)
	}
	c.entries[key] = c.lru.PushFront(galleryCoverItem{key: key, jpg: jpg})
	c.resident += len(jpg)
}

func galleryCoverSupported(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif":
		return true
	default:
		return false
	}
}

func encodeGalleryCover(ctx context.Context, body []byte, size int) ([]byte, error) {
	header, _, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || header.Width < 1 || header.Height < 1 || header.Width > galleryCoverPixelLimit/header.Height {
		return nil, files.ErrUnsupported
	}
	original, _, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return nil, files.ErrUnsupported
	}
	bounds := original.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	edge := max(width, height)
	if edge > size {
		width, height = max(1, width*size/edge), max(1, height*size/edge)
	}
	frame := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := range width {
			sx, sy := bounds.Min.X+(2*x+1)*bounds.Dx()/(2*width), bounds.Min.Y+(2*y+1)*bounds.Dy()/(2*height)
			r, g, b, a := original.At(sx, sy).RGBA()
			white := 0xffff - a
			frame.SetRGBA(x, y, color.RGBA{R: uint8((r + white) >> 8), G: uint8((g + white) >> 8), B: uint8((b + white) >> 8), A: 255})
		}
	}
	var output bytes.Buffer
	if err := jpeg.Encode(&output, frame, &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func (s *Server) galleryCover(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	id := r.PathValue("album")
	if !validVideoToken(id, 32) {
		fail(w, r, "not_found")
		return
	}
	size := r.URL.Query().Get("size")
	if size == "" {
		size = "256"
	}
	if size != "256" && size != "512" {
		fail(w, r, "invalid_request")
		return
	}
	galleries := s.indexedGalleries(auth, r.PathValue("id"))
	if len(galleries) != 1 {
		fail(w, r, "not_found")
		return
	}
	g := galleries[0]
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	album, err := s.store.GalleryAlbum(ctx, auth.principal.ID, g.Scope, id)
	if err != nil || album.Cover == "" || path.Base(album.Cover) != album.Cover {
		fail(w, r, "not_found")
		return
	}
	if !galleryCoverSupported(album.Cover) {
		fail(w, r, "unsupported_file_type")
		return
	}
	root, release, err := s.openRoot(ctx, auth.principal, g.RootID)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer release()
	full := path.Join(g.Directory, album.Directory, album.Cover)
	file, info, err := root.OpenRegular(full)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer file.Close()
	if info.Size < 1 || info.Size > galleryCoverInputLimit {
		fail(w, r, "too_large")
		return
	}
	generation := s.coverCache.epoch()
	key := config.KeyHash(g.Scope + "\x00" + root.Revision + "\x00" + full + "\x00" + info.Version + "\x00" + size)
	unlock, err := s.uploadLocks.acquire(ctx, "gallery-cover-"+key)
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	defer unlock()
	dimension, _ := strconv.Atoi(size)
	jpg, err := s.coverCache.thumbnail(ctx, key, file, dimension, int(info.Size))
	if err == nil {
		err = files.Changed(info, file)
	}
	if err != nil {
		fail(w, r, files.Code(err))
		return
	}
	if !s.active(auth, g.RootID, "read") || !s.active(auth, g.RootID, "list") {
		fail(w, r, "permission_denied")
		return
	}
	s.coverCache.remember(key, jpg, generation)
	w.Header().Set("ETag", "\""+key+"\"")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeContent(w, r, "cover.jpg", time.Time{}, bytes.NewReader(jpg))
}
