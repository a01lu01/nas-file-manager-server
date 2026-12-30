package server

import (
	"net/http"
	"slices"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

// A missing header preserves older workers. An explicit selection may only
// narrow a grant, including for preferred jobs and long-poll wakeups.
type requestedKinds []string

func readWorkerKinds(w http.ResponseWriter, r *http.Request) (requestedKinds, bool) {
	values := r.Header.Values("X-NFM-Task-Kinds")
	if len(values) == 0 {
		return nil, true
	}
	if len(values) == 1 && len(values[0]) <= 128 {
		var out requestedKinds
		for _, value := range strings.Split(values[0], ",") {
			kind := strings.Trim(value, " \t")
			if !slices.Contains(nodeKinds, kind) || slices.Contains(out, kind) {
				fail(w, r, "invalid_request")
				return nil, false
			}
			out = append(out, kind)
		}
		return out, true
	}
	fail(w, r, "invalid_request")
	return nil, false
}

func (k requestedKinds) allows(g nodeGrant, kind string) bool {
	if kind == "automatic_encoding" && !k.allows(g, "assessment") {
		return false
	}
	return (k == nil || slices.Contains(k, kind)) && g.allow(kind)
}

func workerCheckKind(c store.MediaCheck) string {
	if c.Inputs.Assessment != nil && c.Kind == store.MediaKindEncode {
		return "automatic_encoding"
	}
	return c.Kind
}
