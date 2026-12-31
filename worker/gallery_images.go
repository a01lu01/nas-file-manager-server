package main

import (
	"bytes"
	"context"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const galleryImagesAPI = "/api/v1/media-worker/gallery-images/"

type galleryImageTask struct {
	TaskNumber taskNumber `json:"task_number,omitempty"`
	ID         string     `json:"id"`
	Attempt    string     `json:"attempt_id"`
	ExpiresMS  int64      `json:"expires_ms"`
	Bytes      int64      `json:"bytes"`
	Extension  string     `json:"extension"`
	Dimension  int        `json:"dimension"`
	Variant    string     `json:"variant,omitempty"`
}

const imageOutputReserve = 16 << 20

func (w *workArea) heifEnabled() bool {
	// Existing native installations may use a primary FFmpeg with HEIF support.
	return w.c.HEIFFmpeg != "" || !w.c.Container && (w.node == nil || w.node.protocol == "legacy")
}
func (w *workArea) runGalleryImage(ctx context.Context, api *apiClient, used, maxInput int64) (bool, error) {
	preview := w.accepts("preview")
	heif := w.accepts("heif") && w.heifEnabled()
	if !w.canPollImages() || w.draining() || !preview && (!heif || !api.filter && w.node.canStart("preview")) {
		return false, nil
	}
	start := time.Now()
	endpointClaim := galleryImagesAPI + "claim?heif=0"
	if heif {
		endpointClaim = galleryImagesAPI + "claim?heif=1"
	}
	if w.c.GalleryWaitSeconds > 0 {
		endpointClaim += "&wait=" + strconv.Itoa(w.c.GalleryWaitSeconds)
	}
	headers := [][2]string{{"X-NFM-Work-Bytes", strconv.FormatInt(maxInput, 10)}}
	if api.filter {
		var kinds []string
		if preview {
			kinds = append(kinds, "preview")
		}
		if heif {
			kinds = append(kinds, "heif")
		}
		headers = append(headers, [2]string{"X-NFM-Task-Kinds", strings.Join(kinds, ",")})
	}
	reply, err := api.request(ctx, http.MethodPost, endpointClaim, nil, headers...)
	if err != nil {
		return false, err
	}
	defer reply.Body.Close()
	if reply.StatusCode == http.StatusNoContent || reply.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if reply.StatusCode != http.StatusOK {
		return false, serverFault(reply)
	}
	var task galleryImageTask
	if err := decodeLimited(reply.Body, &task); err != nil {
		return false, err
	}
	if !hexToken(task.ID, 64) || !hexToken(task.Attempt, 32) || task.Bytes < 1 || task.Bytes > 24<<20 ||
		(task.Variant != "" && task.Variant != "heif_export") ||
		(task.Variant == "" && !slices.Contains([]int{512, 1600, 1920}, task.Dimension)) ||
		(task.Variant == "heif_export" && task.Extension != ".heic" && task.Extension != ".heif") ||
		!slices.Contains([]string{".jpg", ".jpeg", ".png", ".gif", ".webp", ".avif", ".heic", ".heif", ".bmp", ".tif", ".tiff"}, task.Extension) {
		return false, fault("gallery_image_task_invalid")
	}
	deadline, err := leaseDeadline(start, reply.Header, task.ExpiresMS, 2*time.Minute, 5*time.Second)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	kind := "preview"
	if task.Variant == "heif_export" {
		kind = "heif"
	}
	if !w.canPollImages() {
		return false, fault("task_not_allowed")
	}
	if !w.accepts(kind) || kind == "heif" && !heif || kind == "preview" && !preview {
		return false, fault("task_not_allowed")
	}
	if err := w.checkLocalBudget(); err != nil {
		return false, err
	}
	traceFrom(ctx).startNumbered(task.ID, task.Attempt, kind, task.Bytes, profileReference{}, task.TaskNumber)
	directory, err := os.MkdirTemp(w.c.Directory, "gallery-image-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(directory)
	release, err := w.reserveSpace(filepath.Base(directory), task.Bytes+imageOutputReserve+taskOverhead, used)
	if err != nil {
		return false, err
	}
	defer release()
	source := filepath.Join(directory, "source"+task.Extension)
	endpoint := galleryImagesAPI + task.ID
	attempt := [2]string{"X-NFM-Media-Attempt", task.Attempt}
	stage(ctx, "source")
	err = downloadGalleryImage(ctx, api, endpoint+"/source", source, task.Bytes, attempt)
	if err != nil {
		return false, err
	}
	tools, releaseCPU, err := w.cpuTools(ctx)
	if err != nil {
		return false, err
	}
	stage(ctx, "convert")
	picture, err := tools.convertImageTask(ctx, directory, source, task)
	releaseCPU()
	method := http.MethodPut
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		traceFrom(ctx).update(func(a *activity) { a.Reason = safeReason(err) })
		method = http.MethodPost
		picture = nil
	}
	stage(ctx, "upload")
	traceFrom(ctx).update(func(a *activity) { a.Output = int64(len(picture)) })
	result, err := api.request(ctx, method, endpoint+"/result", picture, attempt, [2]string{"Content-Type", "image/jpeg"})
	if err != nil {
		return false, err
	}
	defer result.Body.Close()
	if result.StatusCode != http.StatusNoContent {
		return false, serverFault(result)
	}
	return true, nil
}

func downloadGalleryImage(ctx context.Context, api *apiClient, endpoint, name string, size int64, attempt [2]string) error {
	response, err := api.request(ctx, http.MethodGet, endpoint, nil, attempt)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return serverFault(response)
	}
	if response.ContentLength != size {
		return fault("source_changed")
	}
	out, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	written, err := io.Copy(out, io.LimitReader(response.Body, size+1))
	closeErr := out.Close()
	if err != nil || closeErr != nil || written != size {
		return fault("source_changed")
	}
	return nil
}

func (c settings) convertImageTask(ctx context.Context, directory, source string, task galleryImageTask) ([]byte, error) {
	if task.Variant == "" {
		return c.galleryJPEG(ctx, directory, source, task.Dimension)
	}
	c.Threads = 1
	output := filepath.Join(directory, "primary.jpg")
	if _, err := c.convertHEIF(ctx, source, output, 91); err != nil {
		return nil, err
	}
	file, err := os.Open(output)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	picture, err := io.ReadAll(io.LimitReader(file, (16<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(picture) == 0 || len(picture) > 16<<20 {
		return nil, fault("heif_output_unavailable")
	}
	return picture, nil
}

func (c settings) galleryJPEG(ctx context.Context, directory, source string, dimension int) ([]byte, error) {
	c.Threads = 1
	if ext := filepath.Ext(source); ext == ".heic" || ext == ".heif" {
		jpg := filepath.Join(directory, "primary.jpg")
		if _, err := c.convertHEIF(ctx, source, jpg, 91); err != nil {
			return nil, err
		}
		source = jpg
	}
	pixels := strconv.Itoa(dimension)
	filter := "scale=w='min(" + pixels + ",iw)':h='min(" + pixels + ",ih)':force_original_aspect_ratio=decrease"
	jpg, err := c.runTool(ctx, directory, c.FFmpeg, 2<<20,
		"-hide_banner", "-loglevel", "error", "-nostdin", "-protocol_whitelist", "file,pipe",
		"-threads", "1", "-filter_threads", "1", "-max_pixels", "64000000", "-i", source,
		"-map", "0:v:0", "-frames:v", "1", "-vf", filter, "-map_metadata", "-1", "-map_chapters", "-1",
		"-threads:v", "1", "-c:v", "mjpeg", "-q:v", "3", "-f", "image2pipe", "pipe:1")
	if err != nil {
		return nil, err
	}
	geometry, err := jpeg.DecodeConfig(bytes.NewReader(jpg))
	if err != nil || geometry.Width < 1 || geometry.Height < 1 || max(geometry.Width, geometry.Height) > dimension {
		return nil, fault("gallery_image_invalid")
	}
	return jpg, nil
}
