package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"strings"
	"time"

	smb "github.com/cloudsoda/go-smb2"
)

type request struct {
	Address  string `json:"address"`
	Share    string `json:"share"`
	Root     string `json:"root"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type report struct {
	Status        string            `json:"status"`
	Stage         string            `json:"stage"`
	Code          string            `json:"code,omitempty"`
	Authenticated bool              `json:"authenticated"`
	Signing       bool              `json:"signing_required"`
	Checks        map[string]string `json:"checks,omitempty"`
}

func (r request) validate() bool {
	_, port, err := net.SplitHostPort(r.Address)
	return err == nil && port != "" && r.Share != "" && r.Root != "." && fs.ValidPath(r.Root) &&
		!strings.ContainsAny(r.Root, "\\\x00") && !strings.ContainsAny(r.Share, "/\\\x00") &&
		len(r.Root) <= 4096 && len(r.Share) <= 255 && r.Username != "" && r.Password != "" &&
		len(r.Username) <= 256 && len(r.Password) <= 1024
}

func code(err error) string {
	if err == nil {
		return "ok"
	}
	var response *smb.ResponseError
	if errors.As(err, &response) {
		switch response.Code {
		case 0xc0000022, 0xc0000061:
			return "permission_denied"
		case 0xc000006d, 0xc000006a, 0xc0000064, 0xc0000072, 0xc0000193:
			return "authentication_failed"
		case 0xc0000034, 0xc000003a, 0xc000000f:
			return "not_found"
		case 0xc0000035:
			return "conflict"
		}
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	if errors.Is(err, fs.ErrPermission) {
		return "permission_denied"
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "not_found"
	}
	if errors.Is(err, fs.ErrExist) {
		return "conflict"
	}
	var network net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &network) && network.Timeout() {
		return "timeout"
	}
	return "backend_error"
}

func probe(ctx context.Context, r request) report {
	result := report{Status: "failed", Stage: "input"}
	if !r.validate() {
		result.Code = "invalid_input"
		return result
	}
	connection, err := (&net.Dialer{}).DialContext(ctx, "tcp", r.Address)
	if err != nil {
		result.Stage, result.Code = "connect", code(err)
		return result
	}
	defer connection.Close()
	stop := context.AfterFunc(ctx, func() { connection.Close() })
	defer stop()
	dialer := smb.Dialer{Initiator: &smb.NTLMInitiator{User: r.Username, Password: r.Password},
		Negotiator: smb.Negotiator{RequireMessageSigning: true}}
	session, err := dialer.DialConn(ctx, connection, r.Address)
	if err != nil {
		result.Stage, result.Code = "authentication", code(err)
		return result
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		session.WithContext(cleanup).Logoff()
	}()
	result.Authenticated, result.Signing = true, true
	share, err := session.WithContext(ctx).Mount(r.Share)
	if err != nil {
		result.Stage, result.Code = "mount", code(err)
		return result
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		share.WithContext(cleanup).Umount()
	}()
	share = share.WithContext(ctx)
	result.Stage = "permissions"
	result.Checks = map[string]string{}
	check := func(name string, err error, expected string) bool {
		actual := code(err)
		result.Checks[name] = actual
		if actual != expected {
			result.Code = "permission_matrix_mismatch"
			return false
		}
		return true
	}
	reference, err := share.ReadFile(path.Join(r.Root, "read-only/reference.txt"))
	if !check("read_only_read", err, "ok") {
		return result
	}
	if string(reference) != "NFM read-only reference\n" {
		result.Code = "reference_content_mismatch"
		return result
	}
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		result.Code = "random_unavailable"
		return result
	}
	name := "probe-" + hex.EncodeToString(random[:]) + ".txt"
	_, err = share.ReadDir(path.Join(r.Root, "denied"))
	if !check("denied_directory", err, "permission_denied") {
		return result
	}
	readonly, err := share.OpenFile(path.Join(r.Root, "read-only", name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if readonly != nil {
		readonly.Close()
	}
	if !check("read_only_create", err, "permission_denied") {
		return result
	}
	if !check("read_only_delete", share.Remove(path.Join(r.Root, "read-only/reference.txt")), "permission_denied") {
		return result
	}
	for _, directory := range []string{"read-write", "upload-only"} {
		filename := path.Join(r.Root, directory, name)
		file, err := share.OpenFile(filename, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if !check(directory+"_create", err, "ok") {
			return result
		}
		body := []byte("NFM bounded permission fixture\n")
		_, err = file.Write(body)
		if err == nil {
			err = file.Sync()
		}
		closeErr := file.Close()
		if err == nil {
			err = closeErr
		}
		if !check(directory+"_write", err, "ok") {
			return result
		}
		actual, err := share.ReadFile(filename)
		if !check(directory+"_readback", err, "ok") {
			return result
		}
		if string(actual) != string(body) {
			result.Code = "written_content_mismatch"
			return result
		}
		expected := "ok"
		if directory == "upload-only" {
			expected = "permission_denied"
		}
		renamed := filename + ".renamed"
		if !check(directory+"_rename", share.Rename(filename, renamed), expected) {
			return result
		}
		if directory == "read-write" {
			filename = renamed
		}
		if !check(directory+"_delete", share.Remove(filename), expected) {
			return result
		}
	}
	result.Status, result.Code = "passed", ""
	return result
}

func main() {
	result := report{Status: "failed", Stage: "input", Code: "invalid_input"}
	defer func() {
		if recover() != nil {
			result.Status, result.Code = "failed", "internal_error"
		}
		json.NewEncoder(os.Stdout).Encode(result)
		if result.Status != "passed" {
			os.Exit(1)
		}
	}()
	decoder := json.NewDecoder(io.LimitReader(os.Stdin, 64<<10))
	decoder.DisallowUnknownFields()
	var input request
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	result = probe(ctx, input)
}
