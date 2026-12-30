package config

// Triggers is a bit set: bitrate, short edge, frame rate, target codec.
type VideoCriteria struct {
	MinSeconds int64  `json:"min_seconds,omitempty"`
	MaxSeconds int64  `json:"max_seconds,omitempty"`
	Codec      string `json:"codec,omitempty"`
	Rate       string `json:"rate,omitempty"`
	Match      string `json:"match,omitempty"`
	Triggers   int    `json:"triggers,omitempty"`
}

func (c VideoCriteria) Valid() bool {
	if c == (VideoCriteria{}) {
		return true
	}
	return c.MinSeconds >= 0 && c.MaxSeconds >= 0 && c.MinSeconds <= 604800 && c.MaxSeconds <= 604800 && (c.MaxSeconds == 0 || c.MaxSeconds >= c.MinSeconds) &&
		(c.Codec == "" || c.Codec == "h264" || c.Codec == "hevc") && (c.Rate == "required" || c.Rate == "ignore" || c.Rate == "trigger") &&
		(c.Triggers&1 != 0) == (c.Rate == "trigger") && c.Triggers >= 0 && c.Triggers <= 15 &&
		((c.Match == "eligible" && c.Triggers == 0) || ((c.Match == "any" || c.Match == "all") && c.Triggers > 0))
}
func (c VideoCriteria) Decision(ms, rate, limit int64, codec string, resize, fast, different bool) (string, string) {
	if !c.Valid() || ms <= 0 || rate <= 0 || codec == "" {
		return "needs_review", "metrics_unavailable"
	}
	if ms < c.MinSeconds*1000 || c.MaxSeconds > 0 && ms > c.MaxSeconds*1000 {
		return "skip", "duration_filter"
	}
	if c.Codec != "" && codec != c.Codec {
		return "skip", "codec_filter"
	}
	if c.Rate == "required" && rate <= limit {
		return "skip", "bitrate_filter"
	}
	bits := 0
	if rate > limit {
		bits |= 1
	}
	if resize {
		bits |= 2
	}
	if fast {
		bits |= 4
	}
	if different {
		bits |= 8
	}
	selected := bits & c.Triggers
	if c.Match == "eligible" || c.Match == "any" && selected != 0 || c.Match == "all" && selected == c.Triggers {
		return "encode_recommended", "rule_matched"
	}
	return "skip", "rule_not_matched"
}
