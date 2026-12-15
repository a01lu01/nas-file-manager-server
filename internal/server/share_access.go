package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type shareAccess struct {
	Mode      string `json:"mode"`
	Revision  string `json:"revision"`
	CodeSalt  string `json:"code_salt,omitempty"`
	CodeProof string `json:"code_proof,omitempty"`
	Download  bool   `json:"allow_download,omitempty"`
}

func (access shareAccess) view() map[string]any {
	return map[string]any{"mode": access.Mode, "revision": access.Revision, "passcode_required": access.CodeProof != "", "allow_download": access.Download}
}

type visitor struct {
	ID, Name, Account string
}

func (s *Server) shareAccess(ctx context.Context, id string) (shareAccess, string, error) {
	raw, err := s.store.ReadMetadata(ctx, "share_access/"+id)
	access := shareAccess{Mode: "anonymous"}
	if raw != "" && err == nil {
		err = json.Unmarshal([]byte(raw), &access)
	}
	return access, raw, err
}

func watchCookie(id string) string { return "nfm_viewer_" + id }

func (s *Server) shareVisitor(r *http.Request, id string, access shareAccess) (visitor, bool) {
	if access.Mode == "anonymous" && access.CodeProof == "" {
		return visitor{}, true
	}
	if !validShareMode(access.Mode) {
		return visitor{}, false
	}
	if access.Mode == "account" && access.CodeProof == "" && s.nas != nil {
		if cookie, err := r.Cookie(sessionCookie); err == nil {
			if account, ok := s.nas.Lookup(cookie.Value); ok && account.ClientID == "" {
				return visitor{ID: account.Principal.ID, Name: account.Name, Account: account.Principal.ID}, true
			}
		}
	}
	cookie, err := r.Cookie(watchCookie(id))
	if err != nil {
		return visitor{}, false
	}
	value, ok := s.readVideoToken("viewer:"+id, cookie.Value, 1024)
	fields := strings.Split(value, ".")
	if !ok || len(fields) != 4 || fields[0] != access.Revision {
		return visitor{}, false
	}
	expires, err := strconv.ParseInt(fields[3], 10, 64)
	name, decErr := base64.RawURLEncoding.DecodeString(fields[2])
	if err != nil || decErr != nil || expires <= time.Now().UnixMilli() {
		return visitor{}, false
	}
	result := visitor{ID: fields[1], Name: string(name)}
	if access.Mode == "account" {
		if s.nas == nil || !strings.HasPrefix(result.ID, "nas-") {
			return visitor{}, false
		}
		result.Account = result.ID
	} else if !validVideoToken(result.ID, 32) {
		return visitor{}, false
	}
	return result, true
}

func (s *Server) sharePlaybackVisitor(r *http.Request, id string) (visitor, bool) {
	access, _, err := s.shareAccess(r.Context(), id)
	if err != nil {
		return visitor{}, false
	}
	return s.shareVisitor(r, id, access)
}

func (s *Server) sharePlaybackAllowed(r *http.Request, id string) bool {
	_, ok := s.sharePlaybackVisitor(r, id)
	return ok
}

type entrance struct {
	Card                                                     shareCard
	Language, Title, Message, Name, Password, Submit, Target string
	CodeLabel                                                string
	Account, Named, WithCode                                 bool
}

var shareEntrance = template.Must(template.New("share-entrance").Parse(`<!doctype html>
<html lang="{{.Language}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{if .Card.Title}}{{.Card.Title}}{{else}}{{.Title}}{{end}}</title>` + shareCardHead + `<style>` + publicShareStyles + `
.share-login{display:grid;gap:12px;max-width:400px}.share-login label{display:grid;gap:5px}
.share-login input{width:100%;padding:8px;border:1px solid #ddd;border-radius:6px}
</style></head><body><main class="share-page"><h1>{{.Title}}</h1><p>{{.Message}}</p>
<form class="share-login" method="post" action="{{.Target}}">
{{if .Named}}<label>{{.Name}}<input required name="name" autocomplete="{{if .Account}}username{{else}}name{{end}}" maxlength="80"></label>{{end}}
{{if .Account}}<label>{{.Password}}<input required name="password" type="password" autocomplete="current-password" maxlength="1024"></label>{{end}}
{{if .WithCode}}<label>{{.CodeLabel}}<input required name="code" type="password" autocomplete="off" maxlength="128"></label>{{end}}
<button type="submit" class="share-button">{{.Submit}}</button></form></main></body></html>`))

func (s *Server) renderShareEntrance(w http.ResponseWriter, r *http.Request, access shareAccess, retry bool) {
	lang := playbackText(r.Header.Get("Accept-Language")).Language
	view := entrance{Language: lang, Account: access.Mode == "account", Named: access.Mode != "anonymous", WithCode: access.CodeProof != "", Target: s.shareRoute("/s/" + r.PathValue("token") + "/access")}
	purpose, id := s.resolveShareToken(r.Context(), r.PathValue("token"))
	view.Card = s.shareCard(r.Context(), lang, purpose, id, "")
	switch lang {
	case "zh-CN":
		view.Title, view.Message, view.Name, view.Password, view.Submit = "访问分享", "请填写姓名后继续。", "姓名", "密码", "继续"
		if view.Account {
			view.Message, view.Name = "请使用 NAS 账号登录后继续。", "NAS 账号"
		}
		if retry {
			view.Message = "登记或登录失败，请核对后重试。"
		}
	case "zh-HK":
		view.Title, view.Message, view.Name, view.Password, view.Submit = "開啟分享", "請填寫姓名後繼續。", "姓名", "密碼", "繼續"
		if view.Account {
			view.Message, view.Name = "請使用 NAS 帳戶登入後繼續。", "NAS 帳戶"
		}
		if retry {
			view.Message = "登記或登入失敗，請核對後重試。"
		}
	default:
		view.Title, view.Message, view.Name, view.Password, view.Submit = "Open share", "Enter your name to continue.", "Name", "Password", "Continue"
		if view.Account {
			view.Message, view.Name = "Sign in with your NAS account to continue.", "NAS username"
		}
		if retry {
			view.Message = "Registration or sign-in failed. Check the details and try again."
		}
	}
	switch lang {
	case "zh-CN":
		view.CodeLabel = "提取码"
		if !view.Named {
			view.Message = "请输入提取码后继续。"
		}
		if retry && view.WithCode {
			view.Message = "访问验证失败，请核对提取码及登录信息。"
		}
	case "zh-HK":
		view.CodeLabel = "提取碼"
		if !view.Named {
			view.Message = "請輸入提取碼後繼續。"
		}
		if retry && view.WithCode {
			view.Message = "存取驗證失敗，請核對提取碼及登入資料。"
		}
	default:
		view.CodeLabel = "Passcode"
		if !view.Named {
			view.Message = "Enter the passcode to continue."
		}
		if retry && view.WithCode {
			view.Message = "Check the passcode and any sign-in details."
		}
	}
	setPlaybackPageHeaders(w)
	w.Header().Set("Content-Security-Policy", w.Header().Get("Content-Security-Policy")+"; form-action 'self'")
	w.Header().Set("Referrer-Policy", "same-origin")
	status := http.StatusOK
	if retry {
		status = http.StatusForbidden
	}
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_ = shareEntrance.Execute(w, view)
	}
}

func (s *Server) gateSharePage(w http.ResponseWriter, r *http.Request, id string) bool {
	access, _, err := s.shareAccess(r.Context(), id)
	if err != nil {
		fail(w, r, "storage_failure")
		return false
	}
	if _, ok := s.shareVisitor(r, id, access); ok {
		return true
	}
	s.renderShareEntrance(w, r, access, false)
	return false
}

func (s *Server) shareTarget(ctx context.Context, token string) (id, owner, root string, expires int64, ok bool) {
	when := time.Now().UnixMilli()
	purpose, id := s.resolveShareToken(ctx, token)
	switch purpose {
	case "share":
		link, err := s.store.GetVideoShare(ctx, id, when)
		return id, link.Owner, link.RootID, link.ExpiresMS, err == nil
	case "folder-share":
		link, err := s.store.GetFolderShare(ctx, id, when)
		return id, link.Owner, link.RootID, link.ExpiresMS, err == nil
	case "image-share":
		link, err := s.store.GetImageShare(ctx, id, when)
		return id, link.Owner, link.RootID, link.ExpiresMS, err == nil
	}

	return
}

func (s *Server) openShareEntrance(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) && !sameOriginForAddress(r, s.config.ShareEndpoint()) {
		fail(w, r, "permission_denied")
		return
	}
	token := r.PathValue("token")
	id, owner, root, expires, ok := s.shareTarget(r.Context(), token)
	if !ok {
		fail(w, r, "not_found")
		return
	}
	if !s.shareVisitorAllowed(r.Context(), id, owner, root) {
		fail(w, r, "not_found")
		return
	}
	access, _, err := s.shareAccess(r.Context(), id)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		fail(w, r, "invalid_request")
		return
	}
	name := strings.TrimSpace(r.PostForm.Get("name"))
	if !s.checkShareCode(access, r.PostForm.Get("code")) || (access.Mode != "anonymous" && (name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 80 || strings.ContainsFunc(name, unicode.IsControl))) {
		s.renderShareEntrance(w, r, access, true)
		return
	}
	viewerID := store.ID()
	validUntil := min(expires, time.Now().Add(7*24*time.Hour).UnixMilli())
	if access.Mode == "account" {
		if s.nas == nil {
			fail(w, r, "capability_unavailable")
			return
		}
		ctx, cancel := files.Deadline(r.Context())
		defer cancel()
		canonical, account, err := s.nas.VerifyViewer(ctx, name, r.PostForm.Get("password"))
		if err != nil {
			s.renderShareEntrance(w, r, access, true)
			return
		}
		name, viewerID = canonical, account
		validUntil = min(expires, time.Now().Add(time.Duration(s.config.NAS.SessionMinutes)*time.Minute).UnixMilli())
	}
	if access.Mode == "registered" || access.Mode == "account" || access.CodeProof != "" {
		value := strings.Join([]string{access.Revision, viewerID, base64.RawURLEncoding.EncodeToString([]byte(name)), strconv.FormatInt(validUntil, 10)}, ".")
		http.SetCookie(w, &http.Cookie{Name: watchCookie(id), Value: s.signVideoToken("viewer:"+id, value),
			Path: s.shareRoute("/"), Expires: time.UnixMilli(validUntil), HttpOnly: true, SameSite: http.SameSiteLaxMode,
			Secure: strings.HasPrefix(s.config.ShareEndpoint(), "https://")})
	}
	http.Redirect(w, r, s.shareRoute("/s/"+token), http.StatusSeeOther)
}

func (s *Server) changeShareAccess(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	var input struct {
		Kind string `json:"kind"`
		Mode string `json:"mode"`
	}
	if !decode(w, r, &input) {
		return
	}
	id := r.PathValue("id")
	if !validVideoToken(id, 32) || !validShareMode(input.Mode) {
		fail(w, r, "invalid_request")
		return
	}
	if input.Mode == "account" && s.nas == nil {
		fail(w, r, "capability_unavailable")
		return
	}
	var owner, root string
	now := time.Now().UnixMilli()
	if input.Kind == "video" {
		link, err := s.store.GetVideoShare(r.Context(), id, now)
		if err != nil {
			fail(w, r, "not_found")
			return
		}
		owner, root = link.Owner, link.RootID
	} else if input.Kind == "folder" {
		link, err := s.store.GetFolderShare(r.Context(), id, now)
		if err != nil {
			fail(w, r, "not_found")
			return
		}
		owner, root = link.Owner, link.RootID
	} else if input.Kind == "image" || input.Kind == "office" || input.Kind == "file" {
		link, err := s.store.GetImageShare(r.Context(), id, now)
		if err != nil {
			fail(w, r, "not_found")
			return
		}
		if link.Kind != input.Kind {
			fail(w, r, "not_found")
			return
		}
		owner, root = link.Owner, link.RootID
	} else {
		fail(w, r, "invalid_request")
		return
	}
	if !s.canManageShare(auth, owner, root) {
		fail(w, r, "permission_denied")
		return
	}
	previous, raw, err := s.shareAccess(r.Context(), id)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	if previous.Mode == input.Mode {
		send(w, http.StatusOK, previous.view())
		return
	}
	access := previous
	access.Mode, access.Revision = input.Mode, store.ID()
	state, _ := json.Marshal(access)
	updated, err := s.store.WriteMetadata(r.Context(), "share_access/"+id, raw, string(state))
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	if !updated {
		fail(w, r, "precondition_failed")
		return
	}
	send(w, http.StatusOK, access.view())
}
