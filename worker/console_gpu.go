package main

import (
	"bytes"
	"encoding/csv"
	"io"
	"strconv"
	"strings"
	"unicode"
)

// Dedicated memory is measured in bytes. Nil means the driver did not
// supply this counter, including hardware without separate video memory.
type adapterSample struct {
	Index  int    `json:"index"`
	Name   string `json:"name"`
	Load   *int   `json:"load"`
	Used   *int64 `json:"used"`
	Total  *int64 `json:"total"`
	Encode *int   `json:"encode"`
	Decode *int   `json:"decode"`
}



func gpuPercent(field string) *int {
	n, err := strconv.Atoi(strings.TrimSpace(field))
	if err != nil || n < 0 || n > 100 {
		return nil
	}
	return &n
}

func gpuBytes(field string) *int64 {
	n, err := strconv.ParseUint(strings.TrimSpace(field), 10, 43)
	if err != nil {
		return nil
	}
	b := int64(n) << 20
	return &b
}

func parseAdapters(raw []byte) []adapterSample {
	r := csv.NewReader(bytes.NewReader(raw))
	r.TrimLeadingSpace = true
	r.FieldsPerRecord = 7
	seen := make(map[int]bool)
	var out []adapterSample
	for len(out) < 64 {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			continue
		}
		id, err := strconv.Atoi(strings.TrimSpace(row[0]))
		name := strings.TrimSpace(row[1])
		if err != nil || id < 0 || id > 65535 || seen[id] || len(name) == 0 || len(name) > 128 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			continue
		}
		seen[id] = true
		used, total := gpuBytes(row[3]), gpuBytes(row[4])
		if total == nil || *total == 0 || used == nil || *used > *total {
			used, total = nil, nil
		}
		out = append(out, adapterSample{Index: id, Name: name, Load: gpuPercent(row[2]), Used: used, Total: total, Encode: gpuPercent(row[5]), Decode: gpuPercent(row[6])})
	}
	return out
}
