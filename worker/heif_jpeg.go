package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// heifBoxes walks box headers without reading media payloads. The primary item
// identifier from pitm is verified by FFmpeg's exact item stream selector.
func heifBoxes(file io.ReaderAt, start, end int64, visit func(string, int64, int64) (bool, error)) error {
	var header [16]byte
	for count := 0; start < end && count < 4096; count++ {
		if end-start < 8 {
			return fault("heif_invalid")
		}
		if _, err := file.ReadAt(header[:8], start); err != nil {
			return fault("heif_invalid")
		}
		size, offset := uint64(binary.BigEndian.Uint32(header[:4])), int64(8)
		switch size {
		case 0:
			size = uint64(end - start)
		case 1:
			if end-start < 16 {
				return fault("heif_invalid")
			}
			if _, err := file.ReadAt(header[8:16], start+8); err != nil {
				return fault("heif_invalid")
			}
			size, offset = binary.BigEndian.Uint64(header[8:]), 16
		}
		if size < uint64(offset) || size > uint64(end-start) {
			return fault("heif_invalid")
		}
		stop, err := visit(string(header[4:8]), start+offset, start+int64(size))
		if err != nil || stop {
			return err
		}
		start += int64(size)
	}
	if start != end {
		return fault("heif_invalid")
	}
	return nil
}

func heifPrimary(file io.ReaderAt, size int64) (uint32, error) {
	var primary uint32
	err := heifBoxes(file, 0, size, func(kind string, start, end int64) (bool, error) {
		if kind != "meta" {
			return false, nil
		}
		if end-start < 4 {
			return false, fault("heif_invalid")
		}
		err := heifBoxes(file, start+4, end, func(item string, begin, limit int64) (bool, error) {
			if item != "pitm" {
				return false, nil
			}
			var payload [8]byte
			n := limit - begin
			if n != 6 && n != 8 {
				return false, fault("heif_invalid")
			}
			if _, err := file.ReadAt(payload[:n], begin); err != nil {
				return false, fault("heif_invalid")
			}
			switch {
			case n == 6 && payload[0] == 0:
				primary = uint32(binary.BigEndian.Uint16(payload[4:6]))
			case n == 8 && payload[0] == 1:
				primary = binary.BigEndian.Uint32(payload[4:8])
			default:
				return false, fault("heif_invalid")
			}
			return true, nil
		})
		return primary != 0, err
	})
	if err != nil {
		return 0, err
	}
	if primary == 0 {
		return 0, fault("heif_primary_missing")
	}
	return primary, nil
}

type heifConversion struct {
	Status      string `json:"status"`
	Path        string `json:"path"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	PrimaryItem uint32 `json:"primary_item"`
}

func (c settings) convertHEIF(ctx context.Context, input, destination string, quality int) (heifConversion, error) {
	if input == "" || destination == "" || quality < 1 || quality > 100 {
		return heifConversion{}, fault("heif_parameters_invalid")
	}
	input, err := filepath.Abs(input)
	if err != nil {
		return heifConversion{}, fault("heif_parameters_invalid")
	}
	destination, err = filepath.Abs(destination)
	sourceExt, outputExt := strings.ToLower(filepath.Ext(input)), strings.ToLower(filepath.Ext(destination))
	if err != nil || sourceExt != ".heic" && sourceExt != ".heif" || outputExt != ".jpg" && outputExt != ".jpeg" {
		return heifConversion{}, fault("heif_parameters_invalid")
	}
	source, err := os.OpenFile(input, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return heifConversion{}, fault("sample_unavailable")
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 8 || info.Size() > c.Quota {
		return heifConversion{}, fault("sample_unavailable")
	}
	id, err := heifPrimary(source, info.Size())
	if err != nil {
		return heifConversion{}, err
	}
	attempt, cancel := context.WithTimeout(ctx, time.Duration(c.DecodeLimitS)*time.Second)
	defer cancel()
	decoder := c.FFmpeg
	if c.HEIFFmpeg != "" {
		decoder = c.HEIFFmpeg
	}
	decoded, err := c.runTool(attempt, c.Directory, decoder, 256<<20,
		"-hide_banner", "-loglevel", "error", "-nostdin", "-protocol_whitelist", "file,pipe",
		"-threads", strconv.Itoa(c.Threads), "-max_pixels", "64000000", "-i", input, "-map", "0:i:"+strconv.FormatUint(uint64(id), 10),
		"-frames:v", "1", "-map_metadata", "-1", "-map_chapters", "-1",
		"-c:v", "png", "-threads:v", "1", "-f", "image2pipe", "pipe:1")
	if err != nil {
		return heifConversion{}, err
	}
	current, err := os.Lstat(input)
	if err != nil || !os.SameFile(current, info) || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
		return heifConversion{}, fault("source_changed")
	}
	limits, err := png.DecodeConfig(bytes.NewReader(decoded))
	if err != nil || limits.Width < 1 || limits.Height < 1 || int64(limits.Width)*int64(limits.Height) > 64_000_000 {
		return heifConversion{}, fault("heif_dimensions_invalid")
	}
	picture, err := png.Decode(bytes.NewReader(decoded))
	if err != nil {
		return heifConversion{}, fault("heif_decode_failed")
	}
	temporary, err := os.CreateTemp(filepath.Dir(destination), ".nfm-heif-*")
	if err != nil {
		return heifConversion{}, fault("heif_output_unavailable")
	}
	defer os.Remove(temporary.Name())
	// Encode the decoded pixels again. EXIF, GPS and XMP never enter the JPEG.
	err = jpeg.Encode(temporary, picture, &jpeg.Options{Quality: quality})
	if err == nil {
		err = temporary.Sync()
	}
	closeErr := temporary.Close()
	if err != nil || closeErr != nil {
		return heifConversion{}, fault("heif_output_unavailable")
	}
	if err := ctx.Err(); err != nil {
		return heifConversion{}, err
	}
	if err := os.Link(temporary.Name(), destination); err != nil {
		return heifConversion{}, fault("heif_output_unavailable")
	}
	return heifConversion{Status: "converted", Path: destination, Width: limits.Width, Height: limits.Height, PrimaryItem: id}, nil
}
