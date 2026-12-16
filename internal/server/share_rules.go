package server

import (
	"context"
	"crypto/hmac"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type fileShareRules struct {
	ExpiresMS int64  `json:"expires_ms"`
	Mode      string `json:"access_mode"`
	Passcode  string `json:"passcode,omitempty"`
	Download  bool   `json:"allow_download"`
}

func validShareMode(mode string) bool {
	return mode == "anonymous" || mode == "registered" || mode == "account"
}

func (s *Server) shareCreation(r *http.Request, input fileShareInput, now time.Time) (store.ShareCreation, int64, string) {
	rules := input.Rules
	if rules == nil && input.NewLink != nil && *input.NewLink {
		return store.ShareCreation{}, 0, "invalid_request"
	}
	if rules == nil {
		return store.ShareCreation{}, now.Add(defaultVideoShareLifetime).UnixMilli(), ""
	}
	key := r.Header.Get("Idempotency-Key")
	if len(key) < 8 || len(key) > 128 || !validShareMode(rules.Mode) ||
		rules.ExpiresMS <= now.UnixMilli() || rules.ExpiresMS > 253402300799000 ||
		!utf8.ValidString(rules.Passcode) || len(rules.Passcode) > 128 || containsControl(rules.Passcode) {
		return store.ShareCreation{}, 0, "invalid_request"
	}
	if rules.Mode == "account" && s.nas == nil {
		return store.ShareCreation{}, 0, "capability_unavailable"
	}
	access := shareAccess{Mode: rules.Mode, Revision: store.ID(), Download: rules.Download}
	if rules.Passcode != "" {
		access.CodeSalt = store.ID()
		access.CodeProof = hex.EncodeToString(s.videoTokenMAC("share-code:"+access.CodeSalt, rules.Passcode))
	}
	body, _ := json.Marshal(input)
	policy, _ := json.Marshal(access)
	return store.ShareCreation{Key: key, Fingerprint: hex.EncodeToString(s.videoTokenMAC("share-creation", string(body))), Policy: string(policy)}, rules.ExpiresMS, ""
}

func containsControl(value string) bool {
	for _, r := range value {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func (s *Server) checkShareCode(access shareAccess, code string) bool {
	if access.CodeProof == "" {
		return true
	}
	proof, err := hex.DecodeString(access.CodeProof)
	return err == nil && len(code) <= 128 && hmac.Equal(proof, s.videoTokenMAC("share-code:"+access.CodeSalt, code))
}

func shareCreationFailure(w http.ResponseWriter, r *http.Request, err error, creation store.ShareCreation) {
	if errors.Is(err, store.ErrShareRulesConflict) {
		failField(w, r, "share_rules_conflict", "rules", "new_link_required")
		return
	}
	if creation.Key != "" && errors.Is(err, store.ErrShareRequestConflict) {
		fail(w, r, "idempotency_conflict")
		return
	}
	fail(w, r, "storage_failure")
}

func (s *Server) priorFileShare(w http.ResponseWriter, r *http.Request, ctx context.Context, root *files.Root, name, owner string, input fileShareInput, creation store.ShareCreation, now int64) bool {
	id, err := s.store.PriorShareCreation(ctx, owner, input.Kind, creation)
	if err != nil {
		if errors.Is(err, store.ErrShareRequestConflict) {
			fail(w, r, "idempotency_conflict")
		} else {
			fail(w, r, "storage_failure")
		}
		return true
	}
	if id == "" {
		return false
	}
	if input.Kind == "folder" {
		_, err = videoParent(root, name)
	} else {
		var file files.File
		file, _, err = root.OpenRegular(name)
		if err == nil {
			file.Close()
		}
	}
	if err != nil {
		fail(w, r, files.Code(err))
		return true
	}
	result := fileShareResult{Kind: input.Kind, Reused: true}
	switch input.Kind {
	case "video":
		var link store.VideoShare
		link, err = s.store.GetVideoShare(ctx, id, now)
		if err == nil {
			video, videoErr := s.store.GetVideo(ctx, link.RootID, link.VideoID)
			err = videoErr
			result.VideoID, result.Revision = link.VideoID, video.MappingRevision
			result.videoShareView = s.shareView(ctx, link)
		}
	case "image", "office", "file":
		var link store.ImageShare
		link, err = s.store.GetImageShare(ctx, id, now)
		if err == nil {
			result.videoShareView = s.imageShareView(ctx, link)
		}
	case "folder":
		var link store.FolderShare
		link, err = s.store.GetFolderShare(ctx, id, now)
		if err == nil {
			result.videoShareView = s.folderShareView(ctx, link)
		}
	}
	if err != nil {
		videoStoreFailure(w, r, err)
		return true
	}
	s.sendFileShare(w, r, http.StatusOK, result, creation)
	return true
}

func (s *Server) buildShareView(ctx context.Context, purpose, id string, expires int64) videoShareView {
	access, _, err := s.shareAccess(ctx, id)
	view := videoShareView{ID: id, URL: s.shareURL(ctx, purpose, id), ExpiresMS: expires}
	if err == nil {
		view.AccessMode, view.PasscodeRequired, view.AllowDownload = access.Mode, access.CodeProof != "", access.Download
	}
	return view
}

func (s *Server) shareDownloadURL(ctx context.Context, id, source string) string {
	access, _, err := s.shareAccess(ctx, id)
	if err != nil || !access.Download {
		return ""
	}
	sep := "?"
	if strings.Contains(source, "?") {
		sep = "&"
	}
	return source + sep + "download=1"
}

func (s *Server) checkShareDownload(w http.ResponseWriter, r *http.Request, id, name string) bool {
	if r.URL.Query().Get("download") != "1" {
		return true
	}
	access, _, err := s.shareAccess(r.Context(), id)
	if err != nil || !access.Download {
		fail(w, r, "not_found")
		return false
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	return true
}

func shareDownloadLabel(language string) string {
	switch language {
	case "zh-CN":
		return "下载"
	case "zh-HK":
		return "下載"
	default:
		return "Download"
	}
}

// Compare inside the store transaction before recording reuse, and again
// before returning an earlier result (its access mode may have changed).
func (s *Server) reuseValidator(rules fileShareRules) func(string, int64) bool {
	return func(raw string, expires int64) bool {
		access := shareAccess{Mode: "anonymous"}
		if raw != "" && json.Unmarshal([]byte(raw), &access) != nil {
			return false
		}
		return rules.ExpiresMS == expires && rules.Mode == access.Mode && rules.Download == access.Download &&
			(rules.Passcode != "") == (access.CodeProof != "") && s.checkShareCode(access, rules.Passcode)
	}
}

func (s *Server) sendFileShare(w http.ResponseWriter, r *http.Request, status int, result fileShareResult, creation store.ShareCreation) {
	if creation.AcceptReuse != nil {
		access, raw, err := s.shareAccess(r.Context(), result.ID)
		if err != nil {
			fail(w, r, "storage_failure")
			return
		}
		if result.AccessMode != access.Mode || !creation.AcceptReuse(raw, result.ExpiresMS) {
			failField(w, r, "share_rules_conflict", "rules", "new_link_required")
			return
		}
	}
	send(w, status, result)
}
