package store

import (
	"database/sql/driver"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"modernc.org/sqlite"
)

// Match before LIMIT: a skipped observation must never starve later uploads.
// SQLite's built-in lower() only folds ASCII, unlike the preview code.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("nfm_media_accept", 6, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		var values [6]string
		for i, v := range args {
			s, ok := v.(string)
			if !ok {
				return int64(0), nil
			}
			values[i] = s
		}
		r := config.AutomaticMedia{Extension: values[1], Exclude: values[2], ExcludeTerms: values[3], OutputSuffix: values[4], CompressedSuffixes: values[5], NoCommonSuffixes: values[5] == ""}
		if r.AcceptName(values[0]) {
			return int64(1), nil
		}
		return int64(0), nil
	})
}

// The monitor and an SMB writer can describe the same object using different
// identity namespaces. Use exact receipts first and retain the legacy
// path/time/size fallback only when a direct version comparison is unavailable.
const recordedOutput = `(EXISTS(SELECT 1 FROM jobs j WHERE j.kind='media_place' AND j.state='succeeded'
 AND json_extract(j.request_json,'$.root_id')=c.root_id
 AND json_extract(j.result_json,'$.target_identity')=json_extract(c.record_json,'$.Identity')
 AND json_extract(j.result_json,'$.target_version')=json_extract(c.record_json,'$.Version')
 AND j.confirmed_bytes=json_extract(c.record_json,'$.SizeBytes'))
 OR EXISTS(SELECT 1 FROM jobs j WHERE j.kind='media_place' AND j.state='succeeded'
 AND j.root_revision=c.revision AND json_extract(j.request_json,'$.root_id')=c.root_id
 AND json_extract(j.result_json,'$.target_path')=c.path
 AND json_extract(j.result_json,'$.target_version') IS NULL
 AND json_extract(j.result_json,'$.target_modified_ms')=json_extract(c.record_json,'$.ModifiedMS')
 AND j.confirmed_bytes=json_extract(c.record_json,'$.SizeBytes'))
 OR EXISTS(SELECT 1 FROM jobs j WHERE j.kind='media_place' AND json_extract(j.request_json,'$.auto_save_source')=1
 AND json_extract(j.request_json,'$.root_id')=c.root_id AND json_extract(j.request_json,'$.media_watch_revision')=c.revision
 AND json_extract(j.result_json,'$.target_path')=c.path
 AND ((j.state IN ('running','stopping') AND json_extract(j.result_json,'$.phase')='publish_pending')
 OR (j.state='succeeded' AND j.confirmed_bytes=json_extract(c.record_json,'$.SizeBytes')
 AND (j.root_revision<>c.revision OR json_extract(j.result_json,'$.target_version') IS NULL)
 AND json_extract(j.result_json,'$.target_modified_ms')=json_extract(c.record_json,'$.ModifiedMS'))))
 OR EXISTS(SELECT 1 FROM video_assets output
 JOIN video_publications publication ON publication.source_asset_id=output.id AND publication.created_ms=output.created_ms
 JOIN video_publications previous ON previous.id=publication.previous_id AND previous.source_asset_id<>output.id
 WHERE output.root_id=c.root_id AND output.root_revision=c.revision
 AND output.identity=json_extract(c.record_json,'$.Identity') AND output.version=json_extract(c.record_json,'$.Version')))`
