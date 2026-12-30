package config

import "slices"

// Webhooks are operator provisioned. Applications cannot set an arbitrary
// destination or read back the signing key through the API.
type Webhook struct {
	ID            string   `json:"id"`
	Application   string   `json:"application"`
	URL           string   `json:"url"`
	SecretFile    string   `json:"secret_file"`
	Events        []string `json:"events"`
	Roots         []string `json:"roots,omitempty"`
	LowSpaceBytes uint64   `json:"low_space_bytes,omitempty"`
}

var webhookEvents = []string{"account.created", "account.disabled", "account.enabled", "account.groups", "account.email", "mail.result", "upload.ready", "upload.completed", "file.moved", "file.renamed", "file.deleted", "video.encoded", "video.replaced", "storage.low"}

func validHooks(all []Webhook) bool {
	if len(all) > 16 {
		return false
	}
	seen := map[string]bool{}
	for _, v := range all {
		_, ok := httpsAddress(v.URL)
		if !ok || len(v.URL) > 2048 || seen[v.ID] || !ValidID(v.ID) || !ValidID(v.Application) || !validManagementFile(v.SecretFile, false) || len(v.Events) == 0 || len(v.Events) > len(webhookEvents) || len(v.Roots) > 128 {
			return false
		}
		seen[v.ID] = true
		for i, e := range v.Events {
			if !slices.Contains(webhookEvents, e) || slices.Contains(v.Events[:i], e) || e == "storage.low" && v.LowSpaceBytes == 0 {
				return false
			}
		}
		for i, r := range v.Roots {
			if !ValidID(r) || slices.Contains(v.Roots[:i], r) {
				return false
			}
		}
	}
	return true
}
