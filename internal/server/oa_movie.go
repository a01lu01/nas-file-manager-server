package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"io"
)

// Walk only metadata boxes. Skip mdat by seeking, even when moov is at EOF.
// Hard bounds apply to malformed files as well as normal recordings.
type movieProbe struct {
	ctx                context.Context
	src                io.ReadSeeker
	remaining          int
	videoHandler, mdat bool
	duration           int64
	width, height      int
	cover              []byte
	coverType          string
}

func (p *movieProbe) read(pos int64, n int) []byte {
	if p.ctx.Err() != nil || n < 1 || n > 256<<10 {
		return nil
	}
	if _, e := p.src.Seek(pos, io.SeekStart); e != nil {
		return nil
	}
	data := make([]byte, n)
	if _, e := io.ReadFull(p.src, data); e != nil {
		return nil
	}
	return data
}
func (p *movieProbe) boxes(pos, end int64, parent string) {
	be := binary.BigEndian
	for end-pos >= 8 && p.remaining > 0 {
		p.remaining--
		header := p.read(pos, 8)
		if header == nil {
			return
		}
		n := int64(be.Uint32(header))
		head := int64(8)
		if n == 1 {
			if end-pos < 16 {
				return
			}
			ext := p.read(pos+8, 8)
			if ext == nil {
				return
			}
			n = int64(be.Uint64(ext))
			head = 16
		} else if n == 0 {
			n = end - pos
		}
		if n < head || n > end-pos {
			return
		}
		start, stop := pos+head, pos+n
		k := string(header[4:])
		switch parent + "/" + k {
		case "/mdat":
			p.mdat = p.mdat || stop > start
		case "mdia/hdlr":
			if stop-start >= 12 && string(p.read(start+8, 4)) == "vide" {
				p.videoHandler = true
			}
		case "trak/mdia", "/moov", "moov/trak", "moov/udta", "meta/ilst", "ilst/covr":
			p.boxes(start, stop, k)
		case "udta/meta", "moov/meta":
			if stop-start >= 4 {
				p.boxes(start+4, stop, k)
			}
		case "moov/mvhd":
			raw := p.read(start, int(min(stop-start, 32)))
			if len(raw) < 20 {
				break
			}
			var scale, ticks uint64
			if raw[0] == 0 {
				scale = uint64(be.Uint32(raw[12:]))
				ticks = uint64(be.Uint32(raw[16:]))
				if ticks == 0xffffffff {
					break
				}
			} else if raw[0] == 1 && len(raw) == 32 {
				scale = uint64(be.Uint32(raw[20:]))
				ticks = be.Uint64(raw[24:])
			}
			if scale > 0 && ticks <= scale*uint64(maxWatchingDuration/1000) {
				p.duration = int64(ticks * 1000 / scale)
			}
		case "trak/tkhd":
			raw := p.read(start, int(min(stop-start, 96)))
			if len(raw) < 84 {
				break
			}
			off := 76
			if raw[0] == 1 {
				off = 88
			} else if raw[0] != 0 {
				break
			}
			if len(raw) < off+8 {
				break
			}
			w, h := int(be.Uint16(raw[off:])), int(be.Uint16(raw[off+4:]))
			if w > 0 && h > 0 && w <= 32768 && h <= 32768 && w*h > p.width*p.height {
				p.width, p.height = w, h
			}
		case "covr/data":
			if p.cover != nil || stop-start <= 8 || stop-start > 8+(256<<10) {
				break
			}
			// One image at most, including invalid candidates.
			p.cover = []byte{}
			data := p.read(start+8, int(stop-start-8))
			cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
			if err == nil && (format == "jpeg" || format == "png") && cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= galleryCoverPixelLimit/cfg.Height {
				p.cover = data
				p.coverType = "image/" + format
			}
		}
		pos = stop
	}
}
