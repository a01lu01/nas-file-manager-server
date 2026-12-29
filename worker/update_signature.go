package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"io"
	"os"
	"strings"
)

// Only the internal channel has a signing identity. Release must get its own
// key before switching on automatic installation.
const internalPublicKey = "xfmet2I6izYoSvdX0IMzO_XDc_Hdaioi-bPycGXTjyw"

func validAsset(m releaseInfo) bool {
	a := m.Install
	if a == nil || a.Size < 1 || a.Size > 1<<30 || !hexToken(a.Digest, 64) {
		return false
	}
	if m.Platform == "windows-amd64" {
		return a.File == strings.TrimSuffix(m.File, ".exe")+".zip"
	}
	return *a == (installAsset{m.File, m.Size, m.Digest})
}
func (s *updateSource) checkSignature(ctx context.Context, raw []byte) bool {
	if s.channel != "internal" {
		return false
	}
	resp, err := s.get(ctx, "latest.json.sig")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	sig, err := io.ReadAll(io.LimitReader(resp.Body, ed25519.SignatureSize+1))
	return err == nil && signedManifest(raw, sig, internalPublicKey)
}
func signedManifest(raw, sig []byte, key string) bool {
	pub, err := base64.RawURLEncoding.DecodeString(key)
	return err == nil && len(pub) == ed25519.PublicKeySize && ed25519.Verify(pub, raw, sig)
}

type progressWriter struct {
	size, n int64
	report  func(int)
}

func (p *progressWriter) Write(data []byte) (int, error) {
	p.n += int64(len(data))
	p.report(min(100, int(100*p.n/p.size)))
	return len(data), nil
}
func installSpace(dir string, size int64) error {
	f, err := os.Open(dir)
	if err != nil {
		return fault("update_storage")
	}
	defer f.Close()
	n, err := fsFreeBytes(f, dir)
	if err != nil || n < size*3+256<<20 {
		return fault("update_space")
	}
	return nil
}
func (s *updateSource) stage(ctx context.Context, ticket, dir string, progress func(int)) (updateResult, error) {
	m, err := s.check(ctx)
	if err != nil {
		return m, err
	}
	if m.Status != "available" || ticket != m.Ticket {
		return m, fault("update_changed")
	}
	if !m.Auto {
		return m, fault("update_signature")
	}
	a := m.Install
	if err = installSpace(dir, a.Size); err != nil {
		return m, err
	}
	m.File, m.Size, m.Digest = a.File, a.Size, a.Digest
	return s.fetch(ctx, m, dir, progress)
}
