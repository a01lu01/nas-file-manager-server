package nas

import (
	"bufio"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"
)

// DSM publishes a small share index below its existing read-only identity
// mount. Never walk a host volume or return the rest of Samba's settings.
type VolumeFolder struct {
	Volume string
	Share  string
}

var volumeName = regexp.MustCompile(`^volume[1-9][0-9]*$`)

func VolumeFolders(directory string) []VolumeFolder {
	return PlatformFolders(directory, "dsm")
}
func PlatformFolders(directory, platform string) []VolumeFolder {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil
	}
	defer root.Close()
	index := "samba/smb.share.conf"
	if platform == "ugos" {
		index = "index/ugos-shares.conf"
	}
	f, err := root.Open(index)
	if err != nil {
		return nil
	}
	defer f.Close()
	const limit = 2 << 20
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > limit {
		return nil
	}
	return readVolumeFolders(io.LimitReader(f, limit))
}

func readVolumeFolders(r io.Reader) []VolumeFolder {
	var out []VolumeFolder
	var name, location string
	var disabled bool
	seen := map[string]bool{}
	finish := func() {
		parts := strings.Split(location, "/")
		if disabled || len(parts) != 3 || parts[0] != "" || !volumeName.MatchString(parts[1]) || parts[2] != name ||
			!utf8.ValidString(name) || len(name) == 0 || len(name) > 255 || name == "." || name == ".." || strings.TrimSpace(name) != name ||
			strings.ContainsAny(name, "/\\\x00\r\n%") || strings.HasPrefix(name, "@") || strings.EqualFold(name, "IPC$") ||
			strings.EqualFold(name, "global") || strings.EqualFold(name, "printers") {
			return
		}
		key := strings.ToLower(name)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, VolumeFolder{parts[1], name})
	}
	scan := bufio.NewScanner(r)
	for scan.Scan() {
		line := strings.TrimSpace(scan.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			finish()
			name, location, disabled = "", "", false
			if strings.HasSuffix(line, "]") {
				name = line[1 : len(line)-1]
			}
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "path":
			if location != "" {
				disabled = true
			}
			if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
				value = value[1 : len(value)-1]
			}
			location = strings.TrimSuffix(value, "/")
		case "available":
			switch strings.ToLower(value) {
			case "yes", "true", "1":
			default:
				disabled = true
			}
		}
	}
	if scan.Err() != nil {
		return nil
	}
	finish()
	return out
}
