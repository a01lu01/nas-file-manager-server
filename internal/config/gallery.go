package config

import (
	"errors"
	"strings"
)

type Gallery struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	RootID    string `json:"root_id"`
	Directory string `json:"directory,omitempty"`
}

func validateGalleries(galleries []Gallery, roots map[string]bool) error {
	identifiers := map[string]bool{}
	for _, gallery := range galleries {
		if !ValidID(gallery.ID) || identifiers[gallery.ID] || !roots[gallery.RootID] ||
			strings.TrimSpace(gallery.Label) == "" || len(gallery.Label) > 256 || strings.ContainsAny(gallery.Label, "\x00\r\n") ||
			!validPrefix(gallery.Directory) {
			return errors.New("config_invalid_gallery")
		}
		identifiers[gallery.ID] = true
	}
	return nil
}
