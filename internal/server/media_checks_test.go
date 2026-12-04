package server

import (
	"bytes"
	"testing"
)

func TestMediaVerificationWorkerRequiresOptIn(t *testing.T) {
	fixture := newFixture(t)
	status, response, _ := fixture.request("POST", "/api/v1/media-checks/claim", fixture.workerKey, "{}", nil)
	if status != 403 || !bytes.Contains(response, []byte("permission_denied")) {
		t.Fatal(status, string(response))
	}
	status, response, _ = fixture.request("GET", "/api/v1/capabilities", fixture.workerKey, "", nil)
	if status != 200 || bytes.Contains(response, []byte("media.verification.worker")) {
		t.Fatal(status, string(response))
	}
}

func TestMediaRangeRequiresOneBoundedClosedRange(t *testing.T) {
	first, last, ok := parseMediaRange("bytes=1-5", 6)
	if !ok || first != 1 || last != 5 {
		t.Fatal(first, last, ok)
	}
	if _, _, ok = parseMediaRange("bytes=0-8388607", 8388608); !ok {
		t.Fatal("rejected the maximum supported range")
	}
	for _, value := range []string{"", "bytes=-5", "bytes=1-", "bytes=0-0,2-2", "bytes=9-8", "bytes=0-8388608", "bytes=9223372036854775808-9223372036854775809"} {
		if _, _, ok = parseMediaRange(value, 8388610); ok {
			t.Fatal("accepted an unsupported range", value)
		}
	}
	if _, _, ok = parseMediaRange("bytes=0-6", 6); ok {
		t.Fatal("accepted a range beyond the pinned size")
	}
}
