package main

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGalleryJPEGKeepsPortraitAspect(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Gallery derivatives use the Linux media worker")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("FFmpeg is unavailable")
	}
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	_, allowed, ok := strings.Cut(string(status), "\nCpus_allowed_list:")
	if !ok {
		t.Fatal("CPU affinity is unavailable")
	}
	list, _, _ := strings.Cut(allowed, "\n")
	dir := t.TempDir()
	original := image.NewRGBA(image.Rect(0, 0, 320, 640))
	original.SetRGBA(0, 0, color.RGBA{R: 100, A: 255})
	name := filepath.Join(dir, "portrait.png")
	file, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, original); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := (settings{FFmpeg: ffmpeg, CPUList: strings.TrimSpace(list)}).galleryJPEG(t.Context(), dir, name, 512)
	if err != nil {
		t.Fatal(err)
	}
	size, err := jpeg.DecodeConfig(bytes.NewReader(got))
	if err != nil || size.Width != 256 || size.Height != 512 {
		t.Fatal(size, err)
	}
}
