package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"path"
	"strings"
)

const InspectionRevision = 2
const MaxInspectionBytes = 64 << 10
const MaxInspectionReads = 128

func IsMP4Candidate(name, mediaType string) bool {
	return mediaType == "video/mp4" && strings.EqualFold(path.Ext(name), ".mp4")
}

var errBudget = errors.New("inspection_budget")

// Result describes a bounded header inspection. It does not attest that the
// entire file has arrived or that all frames can be decoded.
type Result struct {
	Status    string `json:"status"`
	MediaType string `json:"media_type,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
	BytesRead int64  `json:"bytes_read"`
}

type inspectionReader struct {
	ctx       context.Context
	source    io.Reader
	remaining int64
	calls     int
	read      int64
	readError error
}

func (r *inspectionReader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if len(data) == 0 {
		return 0, nil
	}
	if r.remaining == 0 || r.calls == MaxInspectionReads {
		return 0, errBudget
	}
	data = data[:min(int64(len(data)), r.remaining)]
	r.calls++
	n, err := r.source.Read(data)
	r.remaining -= int64(n)
	r.read += int64(n)
	if err != nil && !errors.Is(err, io.EOF) {
		r.readError = err
	}
	return n, err
}

func Inspect(ctx context.Context, source io.Reader) (Result, error) {
	reader := &inspectionReader{ctx: ctx, source: source, remaining: MaxInspectionBytes}
	prefix := make([]byte, 512)
	n, err := io.ReadFull(reader, prefix)
	result := Result{BytesRead: reader.read}
	if errors.Is(err, errBudget) {
		result.Status = "budget_exceeded"
		return result, nil
	}
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return Result{}, err
	}
	if n == 0 {
		result.Status = "empty"
		return result, nil
	}
	prefix = prefix[:n]
	result.MediaType, result.Kind = mediaType(prefix)
	if result.MediaType == "" {
		result.Status = "unrecognized"
		return result, nil
	}
	result.Status = "header_recognized"
	if result.MediaType != "image/png" && result.MediaType != "image/jpeg" && result.MediaType != "image/gif" {
		return result, nil
	}
	config, _, err := image.DecodeConfig(io.MultiReader(bytes.NewReader(prefix), reader))
	result.BytesRead = reader.read
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if reader.readError != nil {
		return Result{}, reader.readError
	}
	if err != nil {
		if errors.Is(err, errBudget) || reader.remaining == 0 || reader.calls == MaxInspectionReads {
			result.Status = "budget_exceeded"
			return result, nil
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, image.ErrFormat) {
			result.Status = "invalid_header"
			return result, nil
		}
		result.Status = "invalid_header"
		return result, nil
	}
	result.Width, result.Height = config.Width, config.Height
	return result, nil
}

func mediaType(data []byte) (string, string) {
	// Inspect the leading file type box within the existing prefix budget.
	if len(data) >= 16 && bytes.Equal(data[4:8], []byte("ftyp")) {
		size := binary.BigEndian.Uint32(data[:4])
		if size >= 16 && size <= uint32(len(data)) && size%4 == 0 {
			switch string(data[8:12]) {
			case "qt  ":
				return "video/quicktime", "video"
			case "heic", "heix", "hevc", "hevx", "mif1", "msf1":
				return "image/heif", "image"
			case "avif", "avis":
				return "image/avif", "image"
			case "avc1":
				return "video/mp4", "video"
			case "isom", "iso2":
				// A generic ISO media brand alone does not establish video.
				for offset := uint32(16); offset < size; offset += 4 {
					if string(data[offset:offset+4]) == "avc1" {
						return "video/mp4", "video"
					}
				}
			}
		}
	}
	contentType := http.DetectContentType(data)
	switch contentType {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/bmp", "image/x-icon":
		return contentType, "image"
	case "video/mp4", "video/webm", "video/avi", "video/mpeg":
		return contentType, "video"
	}
	return "", ""
}
