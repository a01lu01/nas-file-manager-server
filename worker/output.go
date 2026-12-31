package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"time"
)

type uploadDraft struct {
	Size    int64  `json:"size_bytes"`
	SHA256  string `json:"sha256"`
	Offset  int64  `json:"offset"`
	Version string `json:"version"`
	State   string `json:"state"`
}

func (c *apiClient) outputCall(ctx context.Context, task lease, method, suffix string, request []byte, expected uploadDraft) (uploadDraft, error) {
	headers := [][2]string{{"X-NFM-Media-Attempt", task.AttemptID}}
	if method == http.MethodPut {
		headers = append(headers, [2]string{"Content-Type", "application/octet-stream"})
	}
	resp, err := c.request(ctx, method, checksPath+"/"+task.Check.ID+"/output"+suffix, request, headers...)
	if err != nil {
		return uploadDraft{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && (method != http.MethodPost || resp.StatusCode != http.StatusCreated) {
		return uploadDraft{}, serverFault(resp)
	}
	var out uploadDraft
	if err := decodeLimited(resp.Body, &out); err != nil || out.Size != expected.Size || out.SHA256 != expected.SHA256 ||
		out.Offset < 0 || out.Offset > out.Size ||
		!(out.State == "receiving" && out.Offset < out.Size && out.Version == "" ||
			out.State == "ready" && out.Offset == out.Size && hexToken(out.Version, 64)) {
		return uploadDraft{}, fault("output_receipt_invalid")
	}
	return out, nil
}

func (c *apiClient) sendOutputChunk(ctx context.Context, task lease, endpoint string, out uploadDraft, block []byte) (uploadDraft, error) {
	next := out.Offset + int64(len(block))
	for retry := 0; retry < 3; retry++ {
		response, err := c.outputCall(ctx, task, http.MethodPut, endpoint, block, out)
		if err != nil {
			switch codeOf(err) {
			case "offset_mismatch", "request_interrupted":
			default:
				if !canRetry(err) {
					return uploadDraft{}, err
				}
			}
			response, err = c.outputCall(ctx, task, http.MethodGet, "", nil, out)
			if err != nil {
				return uploadDraft{}, err
			}
		}
		if response.Offset == next {
			return response, nil
		}
		if response.Offset != out.Offset {
			return uploadDraft{}, fault("output_offset_changed")
		}
		if err := pause(ctx, time.Duration(retry+1)*time.Second); err != nil {
			return uploadDraft{}, err
		}
	}
	return uploadDraft{}, fault("output_retry_exhausted")
}

func (w *workArea) uploadAndReadBack(ctx context.Context, api *apiClient, task lease, local *os.File, size int64, digest string, buffer []byte) (evidence, error) {
	stage(ctx, "wait_transfer")
	release, slotErr := w.transferSlot(ctx)
	if slotErr != nil {
		return evidence{}, slotErr
	}
	defer release()
	sealYield(ctx)
	if ctx.Err() != nil {
		return evidence{}, context.Cause(ctx)
	}
	stage(ctx, "upload")
	traceFrom(ctx).update(func(a *activity) { a.Output = size })
	expected := uploadDraft{Size: size, SHA256: digest}
	body, err := json.Marshal(struct {
		Size   int64  `json:"size_bytes"`
		SHA256 string `json:"sha256"`
	}{size, digest})
	if err != nil {
		return evidence{}, err
	}
	out, err := api.outputCall(ctx, task, http.MethodPost, "", body, expected)
	if err != nil {
		return evidence{}, err
	}
	progress(ctx, out.Offset, size)
	for out.Offset < size {
		if _, err := w.free(); err != nil {
			return evidence{}, err
		}
		started := time.Now()
		block := buffer[:min(int64(len(buffer)), size-out.Offset)]
		if _, err := local.ReadAt(block, out.Offset); err != nil {
			return evidence{}, err
		}
		out, err = api.sendOutputChunk(ctx, task, "/content?offset="+strconv.FormatInt(out.Offset, 10), out, block)
		if err != nil {
			return evidence{}, err
		}
		progress(ctx, out.Offset, size)
		interval := time.Second * time.Duration(len(block)) / time.Duration(w.c.Rate)
		if err := pause(ctx, max(0, interval-time.Since(started))); err != nil {
			return evidence{}, err
		}
	}
	if out.State != "ready" {
		return evidence{}, fault("media_output_not_ready")
	}
	read := inputDescriptor{Bytes: size, Version: out.Version, MediaType: "video/mp4"}
	route := checksPath + "/" + task.Check.ID + "/output/content"
	stage(ctx, "readback")
	progress(ctx, 0, size)
	sum := sha256.New()
	for offset := int64(0); offset < size; {
		started := time.Now()
		block := buffer[:min(int64(len(buffer)), size-offset)]
		for retry := 0; ; retry++ {
			err := api.readRange(ctx, task, route, read, offset, block)
			if err == nil {
				break
			}
			if retry == 2 || !canRetry(err) {
				return evidence{}, err
			}
			if err := pause(ctx, time.Duration(retry+1)*time.Second); err != nil {
				return evidence{}, err
			}
		}
		sum.Write(block)
		offset += int64(len(block))
		progress(ctx, offset, size)
		interval := time.Second * time.Duration(len(block)) / time.Duration(w.c.Rate)
		if err := pause(ctx, max(0, interval-time.Since(started))); err != nil {
			return evidence{}, err
		}
	}
	readback := hex.EncodeToString(sum.Sum(nil))
	if readback != digest {
		return evidence{}, fault("media_output_digest_mismatch")
	}
	return evidence{Version: out.Version, Bytes: size, TransferSHA256: digest, DiskSHA256: readback}, nil
}
