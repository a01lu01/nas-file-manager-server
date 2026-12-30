package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
)

func TestOABroadcast(t *testing.T) {
	l := lifecycleLab(t)
	send := map[string]any{"send": true, "subject": "Reminder", "body": "Please review"}
	in := map[string]any{"notification": send, "account_ids": []string{l.account.ID, l.account.ID}, "groups": []string{"team"}}
	const route = "notice-batches"
	preview := l.do(t, "POST", route+"/preview", in, 200)
	b, _ := json.Marshal(preview)
	if strings.Contains(string(b), "@") || preview["eligible"] != float64(1) || preview["skipped"] != float64(1) || l.mails != 0 {
		t.Fatal(preview)
	}
	in["confirm"] = true
	in["revision"] = preview["revision"]
	in["offset"] = 5
	l.do(t, "POST", route, in, 412)
	in["offset"] = 0
	for range 2 {
		reply := l.do(t, "POST", route, in, 200)
		if reply["items"].([]any)[0].(map[string]any)["mail"] != "sent" {
			t.Fatal(reply)
		}
	}
	l.mu.Lock()
	if l.mails != 1 {
		t.Error("duplicate mail")
	}
	l.email = "changed@example.test"
	l.mu.Unlock()
	l.do(t, "POST", route, in, 412)
	send["include_password"] = true
	l.do(t, "POST", route, in, 400)
	if l.mails != 1 {
		t.Fatal("unexpected retry")
	}
}

func TestOABatchContinuationAndRecovery(t *testing.T) {
	l := lifecycleLab(t)
	names := []string{}
	var passwd strings.Builder
	for n := 0; n < 6; n++ {
		user := fmt.Sprintf("staff%d", n)
		names = append(names, user)
		fmt.Fprintf(&passwd, "%s:x:%d:100::/nonexistent:/bin/false\n", user, 1300+n)
	}
	if e := os.WriteFile(filepath.Join(l.directory, "passwd"), []byte(passwd.String()), 0600); e != nil {
		t.Fatal(e)
	}
	var ids []string
	for _, user := range names {
		a, e := l.app.accountIdentity(l.app.managementSettings(), user)
		if e != nil {
			t.Fatal(e)
		}
		ids = append(ids, a.ID)
	}
	attempts := map[string]int{}
	l.app.sendWelcome = func(_ context.Context, _ config.WelcomeMail, recipient, user, pass string, _ []string) error {
		l.mu.Lock()
		defer l.mu.Unlock()
		attempts[user]++
		if pass != "" || recipient == "" {
			t.Error("unsafe delivery")
		}
		if len(attempts) == 1 && attempts[user] == 1 {
			return nas.ErrManagementRejected
		}
		return nil
	}
	msg := map[string]any{"send": true, "subject": "Schedule", "body": "Meeting"}
	req := map[string]any{"account_ids": ids, "notification": msg}
	const route = "notice-batches"
	preview := l.do(t, "POST", route+"/preview", req, 200)
	req["confirm"] = true
	req["revision"] = preview["revision"]
	first := l.do(t, "POST", route, req, 200)
	if first["next_offset"] != float64(5) || len(first["items"].([]any)) != 5 {
		t.Fatal(first)
	}
	failed := first["items"].([]any)[0].(map[string]any)
	if failed["mail"] != "failed" {
		t.Fatal(first)
	}
	req["offset"] = 5
	msg["subject"] = "Changed"
	l.do(t, "POST", route, req, 412)
	msg["subject"] = "Schedule"
	for range 2 {
		end := l.do(t, "POST", route, req, 200)
		if end["next_offset"] != nil || len(end["items"].([]any)) != 1 {
			t.Fatal(end)
		}
	}
	body, _ := json.Marshal(map[string]any{"account_id": failed["account_id"], "confirm": true, "mail_stamp": failed["mail_stamp"], "notification": msg})
	headers := map[string]string{"Idempotency-Key": failed["business_key"].(string)}
	for _, want := range []int{200, 412} {
		status, data, _ := l.request("POST", "/api/v1/nas/accounts/"+failed["username"].(string)+"/notice/retry-mail", l.key, string(body), headers)
		if status != want {
			t.Fatal(status, string(data))
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, name := range names {
		count := 1
		if name == failed["username"] {
			count = 2
		}
		if attempts[name] != count {
			t.Fatal(attempts)
		}
	}
}
