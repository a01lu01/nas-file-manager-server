package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestHEIFPrimaryUsesPitmAndRejectsTruncatedBoxes(t *testing.T) {
	box := func(kind string, content []byte) []byte {
		result := make([]byte, 8, 8+len(content))
		binary.BigEndian.PutUint32(result[:4], uint32(8+len(content)))
		copy(result[4:], kind)
		return append(result, content...)
	}
	content := append(make([]byte, 4), box("iinf", []byte{0, 0, 0, 1})...)
	content = append(content, box("pitm", []byte{1, 0, 0, 0, 0, 1, 0, 2})...)
	file := append(box("ftyp", []byte("heic")), box("meta", content)...)
	if id, err := heifPrimary(bytes.NewReader(file), int64(len(file))); err != nil || id != 65538 {
		t.Fatal(id, err)
	}
	if id, err := heifPrimary(bytes.NewReader(file[:len(file)-1]), int64(len(file)-1)); err == nil {
		t.Fatal(id)
	}
}
