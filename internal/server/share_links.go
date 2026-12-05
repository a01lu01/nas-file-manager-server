package server

import (
	"context"
	"encoding/base64"
	"strings"
	"time"
)

func (s *Server) shareURL(ctx context.Context, purpose, id string) string {
	code, err := s.store.ShareCode(ctx, purpose, id, time.Now().UnixMilli())
	if err != nil {
		code = s.signVideoToken(purpose, id)
	}
	return strings.TrimRight(s.config.ShareEndpoint(), "/") + "/s/" + code
}

func (s *Server) resolveShareToken(ctx context.Context, token string) (purpose, id string) {
	if len(token) == 22 {
		if raw, err := base64.RawURLEncoding.Strict().DecodeString(token); err == nil && len(raw) == 16 {
			kind, key, err := s.store.ResolveShareCode(ctx, token)
			if err == nil && validVideoToken(key, 32) {
				return kind, key
			}
		}
		return "", ""
	}
	for _, kind := range []string{"share", "folder-share", "image-share"} {
		if key, ok := s.videoToken(kind, token); ok && validVideoToken(key, 32) {
			return kind, key
		}
	}
	return "", ""
}
