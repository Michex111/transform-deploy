package config

import (
	"errors"
)

// RequestLog is how the request log (internal/requestlog) keeps older days.
type RequestLog struct {
	// RawDays is how many whole days keep every request as reported (CP_REQUEST_LOG_RAW_DAYS, default 2); older days are
	// thinned to a sample whose weights keep every sum exact.
	RawDays int
	// SamplePerHour is how many records one service keeps for each hour of a thinned day (CP_REQUEST_LOG_SAMPLE_PER_HOUR,
	// default 360).
	SamplePerHour int
}

func (r *reader) loadRequestLog() RequestLog {
	return RequestLog{
		RawDays:       r.integer("CP_REQUEST_LOG_RAW_DAYS", 2),
		SamplePerHour: r.integer("CP_REQUEST_LOG_SAMPLE_PER_HOUR", 360),
	}
}

func (l RequestLog) validate() []error {
	var errs []error
	if l.RawDays < 1 || l.RawDays > 30 {
		errs = append(errs, errors.New("CP_REQUEST_LOG_RAW_DAYS must be from 1 to 30"))
	}
	if l.SamplePerHour < 10 {
		errs = append(errs, errors.New("CP_REQUEST_LOG_SAMPLE_PER_HOUR must be at least 10"))
	}
	return errs
}
