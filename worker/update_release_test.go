package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestReleaseTrustAndIsolation(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pk := base64.RawURLEncoding.EncodeToString(pub)
	saved := releasePublicKey
	defer func() { releasePublicKey = saved }()
	m := releaseSample()
	m.Channel = "release"
	m.Install = &installAsset{m.File, m.Size, m.Digest}
	raw, _ := json.Marshal(m)
	sig := ed25519.Sign(priv, raw)
	s := testFeed(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			w.Write(raw)
		case "/latest.json.sig":
			w.Write(sig)
		case "/" + m.File:
			w.Write([]byte("test"))
		default:
			t.Errorf("untrusted path %v", r.URL.Path)
		}
	})
	if _, e := s.check(t.Context()); codeOf(e) != "update_invalid" {
		t.Fatal("cross channel", e)
	}
	s.channel = "release"
	for _, key := range []string{"", internalPublicKey, pk + "=", pk + "\n"} {
		releasePublicKey = key
		if _, e := s.check(t.Context()); codeOf(e) != "update_signature" {
			t.Fatal("bad public key accepted", e)
		}
	}
	releasePublicKey = pk
	a, e := s.check(t.Context())
	if e != nil || !a.Auto || a.Status != "available" {
		t.Fatal(a, e)
	}
	dir := t.TempDir()
	if _, e = s.stage(t.Context(), a.Ticket, dir, func(int) {}); e != nil {
		t.Fatal(e)
	}
	if b, e := os.ReadFile(filepath.Join(dir, m.File)); e != nil || string(b) != "test" {
		t.Fatal(e)
	}
	if _, e = s.download(t.Context(), a.Ticket, t.TempDir()); e != nil {
		t.Fatal(e)
	}
	raw = append(raw, ' ')
	if _, e = s.download(t.Context(), a.Ticket, t.TempDir()); codeOf(e) != "update_signature" {
		t.Fatal("tampered manual installer", e)
	}
	if _, e = s.stage(t.Context(), a.Ticket, t.TempDir(), func(int) {}); codeOf(e) != "update_signature" {
		t.Fatal("tampered auto installer", e)
	}
	m.Install = nil
	raw, _ = json.Marshal(m)
	sig = ed25519.Sign(priv, raw)
	a, e = s.check(t.Context())
	if e != nil || a.Auto {
		t.Fatal("legacy manifest granted automation", a, e)
	}
	s.channel = "internal"
	if s.checkSignature(t.Context(), raw) {
		t.Fatal("release key accepted for internal feed")
	}
}
