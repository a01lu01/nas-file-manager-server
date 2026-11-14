package nas

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

type Identity struct {
	Name   string
	UID    string
	Groups []string
}

var ErrUnauthorized = errors.New("unauthorized")
var ErrUnavailable = errors.New("nas_unavailable")
var ErrCapacity = errors.New("queue_full")

// ReadIdentity uses the NAS's own local account database. Authentication still
// happens over signed SMB, and every file operation uses that SMB identity.
func ReadIdentity(directory, input string) (Identity, error) {
	if input == "" || len(input) > 256 || strings.ContainsAny(input, "\\/@:\x00\r\n") {
		return Identity{}, ErrUnauthorized
	}
	passwd, err := os.Open(filepath.Join(directory, "passwd"))
	if err != nil {
		return Identity{}, ErrUnavailable
	}
	defer passwd.Close()
	reader := bufio.NewScanner(io.LimitReader(passwd, 4<<20))
	var found Identity
	var gid string
	for reader.Scan() {
		parts := strings.Split(reader.Text(), ":")
		if len(parts) != 7 || !strings.EqualFold(parts[0], input) {
			continue
		}
		uid, err := strconv.ParseUint(parts[2], 10, 32)
		if err != nil || uid < 1024 || strings.EqualFold(parts[0], "guest") || found.Name != "" {
			return Identity{}, ErrUnauthorized
		}
		found = Identity{Name: parts[0], UID: parts[2]}
		gid = parts[3]
	}
	if reader.Err() != nil {
		return Identity{}, ErrUnavailable
	}
	if found.Name == "" {
		return Identity{}, ErrUnauthorized
	}
	groups, err := os.Open(filepath.Join(directory, "group"))
	if err != nil {
		return Identity{}, ErrUnavailable
	}
	defer groups.Close()
	reader = bufio.NewScanner(io.LimitReader(groups, 4<<20))
	for reader.Scan() {
		parts := strings.Split(reader.Text(), ":")
		if len(parts) != 4 {
			continue
		}
		member := parts[2] == gid
		for _, user := range strings.Split(parts[3], ",") {
			member = member || user == found.Name
		}
		if member {
			found.Groups = append(found.Groups, parts[0])
		}
	}
	if reader.Err() != nil {
		return Identity{}, ErrUnavailable
	}
	return found, nil
}

func Principal(identity Identity, rules []config.NASRule) config.Principal {
	permissions := map[string]map[string]bool{}
	var order []string
	for _, rule := range rules {
		matched := false
		for _, name := range rule.Users {
			matched = matched || name == identity.Name
		}
		for _, group := range rule.Groups {
			for _, actual := range identity.Groups {
				matched = matched || group == actual
			}
		}
		if !matched {
			continue
		}
		for _, grant := range rule.Grants {
			if permissions[grant.RootID] == nil {
				permissions[grant.RootID] = map[string]bool{}
				order = append(order, grant.RootID)
			}
			for _, permission := range grant.Permissions {
				permissions[grant.RootID][permission] = true
			}
		}
	}
	nameHash := sha256.Sum256([]byte(identity.Name))
	principal := config.Principal{ID: "nas-" + identity.UID + "-" + hex.EncodeToString(nameHash[:8]), Kind: "application", Enabled: true}
	for _, root := range order {
		grant := config.Grant{RootID: root}
		for _, permission := range []string{"list", "read", "upload", "copy", "delete", "jobs", "upload_finalize", "upload_cleanup"} {
			if permissions[root][permission] {
				grant.Permissions = append(grant.Permissions, permission)
			}
		}
		principal.Grants = append(principal.Grants, grant)
	}
	return principal
}
