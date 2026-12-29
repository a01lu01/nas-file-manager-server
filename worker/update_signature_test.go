package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"testing"
)

func TestInstallTrust(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	m := releaseSample()
	m.Install = &installAsset{m.File, m.Size, m.Digest}
	if !validAsset(m) {
		t.Fatal("asset")
	}
	raw, _ := json.Marshal(m)
	sig := ed25519.Sign(key, raw)
	pk := base64.RawURLEncoding.EncodeToString(pub)
	if !signedManifest(raw, sig, pk) || signedManifest(append(raw, ' '), sig, pk) || signedManifest(raw, sig[:12], pk) || signedManifest(raw, sig, internalPublicKey) {
		t.Fatal("signature validation")
	}
	s := testFeed(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			w.Write(raw)
		case "/latest.json.sig":
			w.Write(sig)
		default:
			t.Error("untrusted download")
		}
	})
	info, err := s.check(t.Context())
	if err != nil || info.Auto || info.Ticket == "" {
		t.Fatal(info, err)
	}
	dir := t.TempDir()
	if _, err = s.stage(t.Context(), info.Ticket, dir, nil); codeOf(err) != "update_signature" {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(dir); len(files) > 0 {
		t.Fatal(files)
	}
	if err = installSpace(dir, 1<<57); codeOf(err) != "update_space" {
		t.Fatal(err)
	}
	m.Install.File = "../bad"
	if validAsset(m) {
		t.Fatal("asset traversal")
	}
}
