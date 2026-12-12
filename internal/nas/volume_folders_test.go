package nas

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestVolumeFolders(t *testing.T) {
	input := `[global]
path=/volume1/global
[培训 课程]
    PaTh = "/volume1/培训 课程/"
    valid users = test-user
[Hidden]
 path = /volume2/Hidden
 browseable = no
[alias]
 path=/volume1/somewhere/alias
[redirect]
 path=/volume1/other
[off]
 path=/volume1/off
 available=no
[invalid]
 path=/tmp/invalid
[bad]
 path=/volume1/bad
 path=/volume2/bad
[Hidden]
 path=/volume2/Hidden
[@internal]
 path=/volume1/@internal`
	want := []VolumeFolder{{"volume1", "培训 课程"}, {"volume2", "Hidden"}}
	if got := readVolumeFolders(strings.NewReader(input)); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	dir := t.TempDir()
	if got := VolumeFolders(dir); len(got) != 0 {
		t.Fatal(got)
	}
	if err := os.Mkdir(filepath.Join(dir, "samba"), 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "samba", "smb.share.conf")
	if err := os.WriteFile(file, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	if got := VolumeFolders(dir); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	if err := os.WriteFile(file, make([]byte, 2<<20+1), 0600); err != nil {
		t.Fatal(err)
	}
	if got := VolumeFolders(dir); len(got) != 0 {
		t.Fatal("unexpected entries from oversized metadata")
	}
}
