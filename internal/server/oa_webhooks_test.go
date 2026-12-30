package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestWebhookDeliveryScopedRetryAndRevoke(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	secret := strings.Repeat("local-secret", 4)
	fn := filepath.Join(f.directory, "fixture.key")
	if err := os.WriteFile(fn, []byte(secret), 0600); err != nil {
		t.Fatal(err)
	}
	var n atomic.Int32
	ids := make(chan string, 3)
	receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		signature := hmac.New(sha256.New, []byte(secret))
		signature.Write([]byte(r.Header.Get("X-NFM-Timestamp") + "."))
		signature.Write(b)
		var event store.HookEvent
		if json.Unmarshal(b, &event) != nil || event.Event != "upload.completed" || event.Root != "test" || strings.Contains(string(b), "private") || r.Header.Get("X-NFM-Signature") != "sha256="+hex.EncodeToString(signature.Sum(nil)) {
			t.Error("invalid event")
		}
		ids <- event.ID
		if n.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(204)
	}))
	defer receiver.Close()
	h := config.Webhook{ID: "pilot", Application: "oa", URL: receiver.URL, SecretFile: fn, Roots: []string{"test"}, Events: []string{"upload.completed", "file.deleted", "file.moved", "file.renamed", "mail.result", "account.created", "video.encoded", "video.replaced"}}
	f.app.config.Webhooks = []config.Webhook{h}
	if e := f.app.initHooks(); e != nil {
		t.Fatal(e)
	}
	complete := func(name string) {
		u := f.register(name, 0, "webhook-test-"+name)
		if code, b, _ := f.request("POST", "/api/v1/uploads/"+u.ID+"/complete", f.key, "", nil); code != 200 {
			t.Fatal(code, string(b))
		}
	}
	complete("private-one")
	now := time.Now()
	if !f.app.sendHook(ctx, receiver.Client(), now) || f.app.sendHook(ctx, receiver.Client(), now) || !f.app.sendHook(ctx, receiver.Client(), now.Add(time.Minute)) {
		t.Fatal("lost or duplicated delivery")
	}
	if first, second := <-ids, <-ids; first == "" || first != second {
		t.Fatal("unstable id")
	}
	status, b, _ := f.request("GET", "/api/v1/webhook-deliveries", f.key, "", nil)
	if status != 200 || !strings.Contains(string(b), "delivered") || strings.Contains(string(b), "private") {
		t.Fatal(status, string(b))
	}
	complete("private-two")
	f.app.config.Webhooks[0].Roots = nil
	if !f.app.sendHook(ctx, receiver.Client(), time.Now()) || n.Load() != 2 {
		t.Fatal("subscription scope was bypassed")
	}
	if e := f.app.store.ConfigureHooks(ctx, nil); e != nil {
		t.Fatal(e)
	}
	complete("private-three")
	if f.app.sendHook(ctx, receiver.Client(), time.Now()) {
		t.Fatal("disabled hook ran")
	}
}
