package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"
)

func TestBoundedMovieIndex(t *testing.T) {
	box := func(k string, n int) []byte {
		b := make([]byte, n)
		binary.BigEndian.PutUint32(b, uint32(n))
		copy(b[4:], k)
		return b
	}
	f, m, d := box("ftyp", 16), box("moov", 32), box("mdat", 120)
	if !completeIndex(bytes.Join([][]byte{f, m, d[:8]}, nil), nil, 168) || !completeIndex(append(f, d[:8]...), m, 168) {
		t.Fatal("header or trailer not recognized")
	}
	if completeIndex(d[:8], m[:9], 152) || completeIndex(d[:7], m, 152) || completeIndex(box("moof", 8), m, 40) {
		t.Fatal("truncated or fragmented")
	}
	copy(m[12:], "mvex")
	if completeIndex(d[:8], m, 152) {
		t.Fatal("fragmented index")
	}
}
func TestDecisionMatchesServer(t *testing.T) {
	a, err := os.ReadFile("../internal/config/video_criteria.go")
	if err != nil {
		t.Skip("standalone worker")
	}
	b, err := os.ReadFile("video_criteria.go")
	if err != nil || !bytes.Equal(bytes.SplitN(a, []byte{10}, 2)[1], bytes.SplitN(b, []byte{10}, 2)[1]) {
		t.Fatal("video policy drift")
	}
}
