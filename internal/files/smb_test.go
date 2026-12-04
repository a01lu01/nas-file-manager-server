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

func TestUploadNamespaceAndFinalACLVerification(t *testing.T) {
	owner := "S-1-5-21-1-2-3-1470"
	service := "S-1-5-21-1-2-3-1039"
	for _, test := range []struct {
		text  string
		valid bool
	}{
		{"O:" + owner + "D:P(A;OICI;FA;;;" + owner + ")(A;OICI;FA;;;" + service + ")", true},
		{"O:" + owner + "D:P(A;OICI;FA;;;" + owner + ")(A;OICI;FA;;;WD)", false},
		{"O:" + owner + "D:P(A;OICI;FR;;;" + owner + ")(A;OICI;FA;;;" + service + ")", false},
	} {
		descriptor, err := sddl.FromString(test.text)
		if err != nil {
			t.Fatal(err)
		}
		if err = validateUploadDescriptor(descriptor.Binary(), owner, service); (err == nil) != test.valid {
			t.Fatal(test.text, err)
		}
	}
	template, _ := sddl.FromString("O:" + owner + "D:(D;;SD;;;" + owner + ")(A;;FR;;;" + owner + ")")
	protected, _ := sddl.FromString("O:" + owner + "D:P(D;;SD;;;" + owner + ")(A;;FR;;;" + owner + ")")
	if err := verifyRestoredACL(template.Binary(), protected.Binary(), true); err != nil {
		t.Fatal(err)
	}
	inherited, _ := sddl.FromString("O:" + owner + "D:(A;ID;FR;;;" + owner + ")")
	restore, err := uploadRestoreDescriptor(inherited.Binary(), true)
	if err != nil {
		t.Fatal(err)
	}
	if protected, err := SecurityProtected(restore.Binary()); err != nil || !protected {
		t.Fatal("missing protection in the transmitted descriptor", err)
	}
	if err := verifyRestoredACL(inherited.Binary(), restore.Binary(), true); err != nil {
		t.Fatal(err)
	}
	broader, _ := sddl.FromString("O:" + owner + "D:P(A;;FA;;;" + owner + ")")
	if verifyRestoredACL(template.Binary(), broader.Binary(), true) == nil {
		t.Fatal("accepted broader ACL")
	}
	if verifyRestoredACL(template.Binary(), protected.Binary(), false) == nil {
		t.Fatal("ignored inheritance protection")
	}
	for size := 0; size < 20; size++ {
		if verifyRestoredACL(template.Binary(), make([]byte, size), true) == nil {
			t.Fatal("accepted truncated ACL")
		}
	}
}
