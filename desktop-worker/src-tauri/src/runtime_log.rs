use serde_json::{json, Value};

// Only transport stable worker fields to the webview. In particular, stderr
// may contain ffmpeg diagnostics, URLs, source names and host paths.
pub fn project(line: &str) -> String {
    if let Some(text) = line.strip_prefix("hw_encoder_probe_failed encoder=") {
        let name = text.split_ascii_whitespace().next().unwrap_or_default();
        let encoder = match name {
            "h264_nvenc" | "hevc_nvenc" | "h264_qsv" | "hevc_qsv" | "h264_amf" | "hevc_amf"
            | "h264_videotoolbox" | "hevc_videotoolbox" => name,
            _ => "other",
        };
        return json!({"status":"encoder_unavailable","encoder":encoder}).to_string();
    }
    let mut safe = json!({});
    if let Ok(value) = serde_json::from_str::<Value>(line) {
        for key in ["status", "code", "level"] {
            if let Some(s) = value[key].as_str() {
                if (1..=64).contains(&s.len())
                    && s.bytes()
                        .all(|b| b.is_ascii_lowercase() || b == b'_' || b.is_ascii_digit())
                {
                    safe[key] = json!(s);
                }
            }
        }
        if let Some(number) = value["task_number"].as_str() {
            if (13..=29).contains(&number.len())
                && number.starts_with(['M', 'I'])
                && number.bytes().enumerate().skip(1).all(|(i, b)| {
                    if i == number.len() - 5 {
                        b == b'-'
                    } else {
                        b.is_ascii_digit()
                    }
                })
            {
                safe["task_number"] = json!(number);
            }
        }
    }
    safe.to_string()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn fields_are_projected_before_logging() {
        let line = project(
            r#"{"status":"task_waiting","task_number":"M1224001-2026","code":"workspace_quota","url":"https://example.org/private","token":"secret"}"#,
        );
        assert!(line.contains("M1224001-2026") && line.contains("workspace_quota"));
        assert!(!line.contains("secret") && !line.contains("private"));
        assert_eq!(project("some unknown source path"), "{}");
        assert!(!project("hw_encoder_probe_failed encoder=h264_qsv detail=/path").contains("path"));
    }
}
