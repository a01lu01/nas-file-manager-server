package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestInspectionWithHDDMediaFixtures(t *testing.T) {
	fixtures := os.Getenv("NFM_WORKER_FIXTURE_DIR")
	if fixtures == "" {
		t.Skip("runs on the media host with generated HDD fixtures")
	}
	work := t.TempDir()
	conf := settings{Directory: work, FFmpeg: "/usr/bin/ffmpeg", FFprobe: "/usr/bin/ffprobe",
		CPUList: "0-17,40-57", Threads: 18, ToolVersion: "6.1.1-3ubuntu5", DecodeLimitS: 60}
	if err := conf.checkTools(t.Context()); err != nil {
		t.Fatal(err)
	}
	source, err := conf.inspect(t.Context(), work, filepath.Join(fixtures, "source.mov"), "video/quicktime")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(fixtures, "same-node.mp4")
	candidate, err := conf.inspect(t.Context(), work, path, "video/mp4")
	if err != nil || len(source.TrackIndexes) != 2 || len(candidate.TrackIndexes) != 2 ||
		source.DecodedFrames != 540 || candidate.DecodedFrames != 540 || len(compareMedia(source, candidate)) != 0 {
		t.Fatal(source, candidate, err)
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	broken, err := os.OpenFile(filepath.Join(work, "truncated.mp4"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.CopyN(broken, f, info.Size()/2)
	if err := broken.Close(); copyErr != nil || err != nil {
		t.Fatal(copyErr, err)
	}
	if _, err := conf.inspect(t.Context(), work, "truncated.mp4", "video/mp4"); codeOf(err) != "decode_failed" {
		t.Fatal("truncated MP4 did not fail full decoding", err)
	}
}
