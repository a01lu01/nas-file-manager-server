package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func recordFilter(w http.ResponseWriter, r *http.Request) (store.RecordFilter, bool) {
	values := r.URL.Query()
	filter := store.RecordFilter{Query: strings.TrimSpace(values.Get("q")), State: values.Get("state")}
	directory := values.Get("directory")
	if directory != "" && directory != "." {
		var err error
		filter.Directory, err = files.Path(directory, false)
		if err != nil {
			fail(w, r, "invalid_request")
			return filter, false
		}
	}
	for _, bound := range []struct {
		key   string
		value *int64
	}{{"from_ms", &filter.FromMS}, {"until_ms", &filter.UntilMS}} {
		if text := values.Get(bound.key); text != "" {
			stamp, err := strconv.ParseInt(text, 10, 64)
			if err != nil || stamp < 0 {
				fail(w, r, "invalid_request")
				return filter, false
			}
			*bound.value = stamp
		}
	}
	if len(filter.Query) > 512 || len(filter.State) > 64 ||
		filter.UntilMS != 0 && filter.FromMS >= filter.UntilMS {
		fail(w, r, "invalid_request")
		return filter, false
	}
	return filter, true
}

// A saved path is used only as a database prefilter. The visible path may
// have changed or may be redacted by access checks, so verify it at the view.
func visibleRecordMatches(f store.RecordFilter, state, name string) bool {
	return (f.State == "" || state == f.State) &&
		(f.Query == "" || strings.Contains(strings.ToLower(name), strings.ToLower(f.Query))) &&
		(f.Directory == "" || name == f.Directory || strings.HasPrefix(name, f.Directory+"/"))
}
