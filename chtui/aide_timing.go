package main

import (
	"encoding/json"
	"os"
	"time"
)

type aideTimingEvent struct {
	SegmentSequence uint64 `json:"segment_sequence,omitempty"`
	Revision        uint64 `json:"revision,omitempty"`
	LastVoiceMS     int64  `json:"last_voice_ms,omitempty"`
	ThinkingMS      int64  `json:"thinking_ms,omitempty"`
	SynthesisMS     int64  `json:"synthesis_ms,omitempty"`
	Stage           string `json:"stage"`
	Session         string `json:"session"`
	AtMS            int64  `json:"at_ms"`
	CaptureID       uint64 `json:"capture_id,omitempty"`
	RequestID       uint64 `json:"request_id,omitempty"`
	JobID           string `json:"job_id,omitempty"`
	MergedID        uint64 `json:"merged_request_id,omitempty"`
	Kind            string `json:"kind,omitempty"`
	Reason          string `json:"reason,omitempty"`
	ExpiresMS       int64  `json:"expires_ms,omitempty"`
	SegmentEndMS    int64  `json:"segment_end_ms,omitempty"`
	DurationMS      int64  `json:"duration_ms,omitempty"`
}

func (s *aideSession) nextTimingID() uint64 {
	s.timingID++
	return s.timingID
}

// Timing data is opt-in and excludes room audio, transcripts and user names.
func (m *model) recordAideTiming(s *aideSession, at time.Time, event aideTimingEvent) {
	path := os.Getenv("CHTUI_AIDE_TIMING_LOG")
	if path == "" || s == nil || s.timingError {
		return
	}
	event.Session, event.AtMS = s.id, at.UnixMilli()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err == nil {
		err = json.NewEncoder(file).Encode(event)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		s.timingError = true
		m.logf("Could not write the AI voice timing log: %v", err)
	}
}

func (m *model) recordAideRequest(req aideRequest, at time.Time, event aideTimingEvent) {
	event.RequestID, event.CaptureID, event.Kind = req.id, req.captureID, req.via
	event.Revision = req.revision
	if !req.lastVoice.IsZero() {
		event.LastVoiceMS = req.lastVoice.UnixMilli()
	}
	if !req.queuedAt.IsZero() {
		event.ExpiresMS = req.expiresAt().UnixMilli()
	}
	m.recordAideTiming(m.sh.live.aide.session, at, event)
}
