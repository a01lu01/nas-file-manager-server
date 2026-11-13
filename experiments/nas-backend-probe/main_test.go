package main

import (
	"context"
	"fmt"
	"io/fs"
	"testing"

	smb "github.com/cloudsoda/go-smb2"
)

func TestInputBoundaries(t *testing.T) {
	valid := request{Address: "127.0.0.1:445", Share: "test", Root: "project/identity-probe", Username: "test", Password: "in-memory-test-value"}
	if !valid.validate() {
		t.Fatal("rejected valid fixture")
	}
	for _, root := range []string{"", ".", "../outside", "/absolute", "x/../y", "x\\..\\y", "x\x00y"} {
		invalid := valid
		invalid.Root = root
		if invalid.validate() {
			t.Fatal("accepted invalid root")
		}
	}
	missing := valid
	missing.Password = ""
	if missing.validate() {
		t.Fatal("accepted missing credentials")
	}
}

func TestStableErrorCodes(t *testing.T) {
	for _, test := range []struct {
		status uint32
		code   string
	}{{0xc0000022, "permission_denied"}, {0xc000006d, "authentication_failed"}, {0xc0000034, "not_found"}, {0xc0000035, "conflict"}} {
		err := fmt.Errorf("operation: %w", &smb.ResponseError{Code: test.status})
		if actual := code(err); actual != test.code {
			t.Fatal(actual, test.code)
		}
	}
	if code(context.Canceled) != "cancelled" || code(context.DeadlineExceeded) != "timeout" {
		t.Fatal("lost cancellation classification")
	}
	if code(fmt.Errorf("operation: %w", fs.ErrPermission)) != "permission_denied" {
		t.Fatal("lost translated permission error")
	}
}
