package files

import (
	"errors"
	"io/fs"
	"testing"

	smb "github.com/cloudsoda/go-smb2"
	"github.com/cloudsoda/sddl"
)

func TestPrivateSMBDescriptorAcceptsOnlyOwnerAndSystem(t *testing.T) {
	owner := "S-1-5-21-1-2-3-1470"
	for _, value := range []struct {
		text     string
		accepted bool
	}{
		{"O:" + owner + "D:P(A;OICI;FA;;;" + owner + ")", true},
		{"O:" + owner + "D:P(A;OICI;FA;;;" + owner + ")(A;OICI;FA;;;SY)", true},
		{"O:" + owner + "D:(A;OICI;FA;;;" + owner + ")", false},
		{"O:" + owner + "D:P(A;OICI;FA;;;WD)", false},
		{"O:" + owner + "D:P(A;;FR;;;" + owner + ")", false},
	} {
		descriptor, err := sddl.FromString(value.text)
		if err != nil {
			t.Fatal(err)
		}
		err = validatePrivateDescriptor(descriptor.Binary(), owner)
		if (err == nil) != value.accepted {
			t.Fatal(value.text, err)
		}
	}
	for length := 0; length < 20; length++ {
		if validatePrivateDescriptor(make([]byte, length), owner) == nil {
			t.Fatal("truncated descriptor accepted")
		}
	}
}

func TestSMBErrorsRemainStructured(t *testing.T) {
	for code, want := range map[uint32]error{0xc0000022: fs.ErrPermission, 0xc0000034: fs.ErrNotExist, 0xc0000035: fs.ErrExist, 0xc00000bb: ErrUnsupported} {
		if !errors.Is(normalizeSMBError(&smb.ResponseError{Code: code}), want) {
			t.Fatal(code)
		}
	}
	if cleanResolved("\\project\\child") != "/project/child" {
		t.Fatal("invalid resolved path")
	}
}
