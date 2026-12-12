package config

import (
	"errors"
	"strings"
)

// Volume describes the paths exposed beneath a storage-volume entry in the web
// file browser. Each location uses the original root's identity and permissions.
type Volume struct {
	ID        string           `json:"id"`
	Label     string           `json:"label"`
	Locations []VolumeLocation `json:"locations"`
}

type VolumeLocation struct {
	RootID    string `json:"root_id"`
	Path      string `json:"path"`
	Directory string `json:"directory,omitempty"`
}

func validateVolumes(volumes []Volume, roots map[string]bool) error {
	volumeIDs := map[string]bool{}
	usedRoots := map[string][]string{}
	for _, volume := range volumes {
		if !ValidID(volume.ID) || volumeIDs[volume.ID] || strings.TrimSpace(volume.Label) == "" ||
			len(volume.Label) > 256 || strings.ContainsAny(volume.Label, "\x00\r\n") || len(volume.Locations) == 0 {
			return errors.New("config_invalid_volume")
		}
		volumeIDs[volume.ID] = true
		paths := make([]string, 0, len(volume.Locations))
		for _, location := range volume.Locations {
			if !roots[location.RootID] || !validPrefix(location.Path) || !validPrefix(location.Directory) ||
				strings.ContainsAny(location.Path+location.Directory, "\r\n") {
				return errors.New("config_invalid_volume_location")
			}
			for _, previous := range paths {
				if withinPrefix(previous, location.Path) || withinPrefix(location.Path, previous) {
					return errors.New("config_overlapping_volume_locations")
				}
			}
			paths = append(paths, location.Path)
			for _, previous := range usedRoots[location.RootID] {
				if withinPrefix(previous, location.Directory) || withinPrefix(location.Directory, previous) {
					return errors.New("config_invalid_volume_location")
				}
			}
			usedRoots[location.RootID] = append(usedRoots[location.RootID], location.Directory)
		}
	}
	return nil
}
