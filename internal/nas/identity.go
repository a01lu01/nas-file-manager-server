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
	return ReadAccount(config.NAS{IdentityDirectory: directory}, input)
}

// UGOS has a different local UID range. Only explicit human accounts selected
// by the administrator may pass the platform-specific identity check.
func ReadAccount(c config.NAS, input string) (Identity, error) {
	directory := c.IdentityDirectory
	ug := c.Platform == "ugos"

	if input == "" || len(input) > 256 || strings.ContainsAny(input, "\\/@:\x00\r\n") {
		return Identity{}, ErrUnauthorized
	}
	passwd, err := os.Open(filepath.Join(directory, "passwd"))
	if err != nil {
		return Identity{}, ErrUnavailable
	}
	defer passwd.Close()
	reader := bufio.NewScanner(io.LimitReader(passwd, 4<<20))
	if ug {
		if st, err := passwd.Stat(); err != nil || st.Size() > 4<<20 {
			return Identity{}, ErrUnavailable
		}
	}
	seen := map[string]int{}
	var found Identity
	var gid string
	for reader.Scan() {
		parts := strings.Split(reader.Text(), ":")
		if ug && len(parts) == 7 {
			seen[parts[2]]++
		}
		if len(parts) != 7 || !strings.EqualFold(parts[0], input) {
			continue
		}
		uid, err := strconv.ParseUint(parts[2], 10, 32)
		if ug {
			approved := false
			for _, r := range c.Rules {
				for _, u := range r.Users {
					if u == parts[0] {
						approved = true
					}
				}
			}
			if !approved || uid < 1000 || uid >= 60000 || strconv.FormatUint(uid, 10) != parts[2] || strings.HasSuffix(parts[6], "/nologin") || strings.HasSuffix(parts[6], "/false") || strings.EqualFold(parts[0], "nobody") || strings.EqualFold(parts[0], "root") {
				return Identity{}, ErrUnauthorized
			}
		}
		if err != nil || (!ug && uid < 1024) || strings.EqualFold(parts[0], "guest") || found.Name != "" {
			return Identity{}, ErrUnauthorized
		}
		found = Identity{Name: parts[0], UID: parts[2]}
		gid = parts[3]
	}
	if reader.Err() != nil {
		return Identity{}, ErrUnavailable
	}
	if found.Name == "" || (ug && seen[found.UID] != 1) {
		return Identity{}, ErrUnauthorized
	}
	groups, err := os.Open(filepath.Join(directory, "group"))
	if err != nil {
		return Identity{}, ErrUnavailable
	}
	defer groups.Close()
	if ug {
		if st, err := groups.Stat(); err != nil || st.Size() > 4<<20 {
			return Identity{}, ErrUnavailable
		}
	}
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
		principal.Grants = append(principal.Grants, config.Grant{RootID: root, Permissions: config.OrderedRootPermissions(permissions[root])})
	}
	return principal
}

// ResolveOwner checks the current UID, name hash and group rules. This is not
// authentication and must never create a NAS session or a general file grant.
func ResolveOwner(directory, id string, rules []config.NASRule) (config.Principal, bool) {
	return ResolveAccountOwner(config.NAS{IdentityDirectory: directory, Rules: rules}, id)
}
func ResolveAccountOwner(c config.NAS, id string) (config.Principal, bool) {
	directory, rules := c.IdentityDirectory, c.Rules
	parts := strings.Split(id, "-")
	if len(parts) != 3 || parts[0] != "nas" || len(parts[2]) != 16 {
		return config.Principal{}, false
	}
	file, err := os.Open(filepath.Join(directory, "passwd"))
	if err != nil {
		return config.Principal{}, false
	}
	defer file.Close()
	scan := bufio.NewScanner(io.LimitReader(file, 4<<20))
	name := ""
	for scan.Scan() {
		fields := strings.Split(scan.Text(), ":")
		if len(fields) == 7 && fields[2] == parts[1] {
			if name != "" {
				return config.Principal{}, false
			}
			name = fields[0]
		}
	}
	if scan.Err() != nil || name == "" {
		return config.Principal{}, false
	}
	identity, err := ReadAccount(c, name)
	if err != nil {
		return config.Principal{}, false
	}
	principal := Principal(identity, rules)
	return principal, principal.ID == id
}
