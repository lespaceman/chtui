package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAideTimingCorrelatesCaptureWithPlayback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "timing.jsonl")
	t.Setenv("CHTUI_AIDE_TIMING_LOG", path)
	t.Setenv("CHTUI_AIDE_LEGACY_PLAYBACK", "0")
	m, commands := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	captured := time.Now().Add(-time.Second).Truncate(time.Millisecond)
	wav := greetingWAV(make([]byte, 4800))
	m.roomAudio(AudioEvent{ID: s.id, UID: 7, StartedMS: captured.UnixMilli(), Data: base64.StdEncoding.EncodeToString(wav)})
	captureID := s.timingID
	m.transcriptReceived(transcriptMsg{
		l: l, s: s, at: captured, uid: 7, speaker: "Ada", text: "Hey tester, tell a joke", captureID: captureID, finishedAt: time.Now(),
	})
	m.voiceWakeDue(voiceWakeTickMsg{l: l, s: s, uid: 7, gen: s.wakes[7].gen})
	job := l.greetings.job
	if job == nil {
		t.Fatal("voice request did not reach preparation")
	}
	m.greetingReady(greetingReadyMsg{l: l, job: job, audio: wav})
	lines := strings.Split(strings.TrimSpace(commands.String()), "\n")
	var command greetingPlayback
	if err := json.Unmarshal([]byte(strings.TrimPrefix(lines[len(lines)-1], "greeting ")), &command); err != nil {
		t.Fatal(err)
	}
	if command.Kind != "direct" || command.ExpiresMS != job.request.expiresAt().UnixMilli() {
		t.Fatalf("unexpected playback command: %+v", command)
	}
	started := time.Now().UnixMilli()
	m.audioEvent(AudioEvent{Type: "greeting-waiting", ID: job.id, AtMS: started})
	m.audioEvent(AudioEvent{Type: "greeting-started", ID: job.id, AtMS: started})
	stopCaptureID := s.nextTimingID()
	m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: "tester, നിർത്തൂ", captureID: stopCaptureID})
	stopped := time.Now().UnixMilli()
	m.audioEvent(AudioEvent{Type: "greeting-ended", ID: job.id, Why: "stop_command", AtMS: stopped})
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "Ada") || strings.Contains(string(raw), "tell a joke") {
		t.Fatal("timing log contains conversation data")
	}
	events := map[string]aideTimingEvent{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var event aideTimingEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		events[event.Stage] = event
	}
	for _, stage := range []string{"capture", "capture_received", "transcription_dispatch", "transcription_done", "request_commit", "preparation_dispatch", "audio_ready", "floor_wait", "playback_start"} {
		if event := events[stage]; event.CaptureID != captureID || event.Session != s.id || event.AtMS == 0 {
			t.Fatalf("bad %s event: %+v", stage, event)
		}
	}
	if events["capture"].AtMS != captured.UnixMilli() || events["playback_start"].AtMS != started || events["playback_start"].RequestID != events["request_commit"].RequestID {
		t.Fatalf("capture, commit and playback are not correlated: %+v", events)
	}
	if event := events["voice_stop_worker"]; event.AtMS != stopped || event.CaptureID != stopCaptureID || event.JobID != job.id {
		t.Fatalf("worker stop did not correlate with the spoken command: %+v", event)
	}
}

func TestAideDropsExpiredPreparedAudioBeforeWorkerHandoff(t *testing.T) {
	m, commands := greetingModel(t)
	l := m.sh.live
	enableTestAide(t, &m)
	m.enqueueAide(RoomUser{UserID: 7}, "say hello", "chat")
	m.nextGreeting()
	job := l.greetings.job
	job.request.queuedAt = time.Now().Add(-aideMaxAge - time.Second)
	commands.Reset()
	m.greetingReady(greetingReadyMsg{l: l, job: job, audio: greetingWAV([]byte{0, 0})})
	if l.greetings.job != nil || commands.Len() != 0 {
		t.Fatal("expired audio reached worker or remained active")
	}
}

func TestAideExpiresReadyPrefetchWhileAnotherReplyIsActive(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	enableTestAide(t, &m)
	m.enqueueAide(RoomUser{UserID: 7}, "say hello", "chat")
	m.enqueueAide(RoomUser{UserID: 8}, "say goodbye", "chat")
	m.nextGreeting()
	active, prep := l.greetings.job, l.greetings.prep
	m.greetingReady(greetingReadyMsg{l: l, job: prep, audio: greetingWAV([]byte{0, 0})})
	prep.request.queuedAt = time.Now().Add(-aideMaxAge - time.Second)
	m.expireWaitingAide()
	if l.greetings.prep != nil || l.greetings.job != active {
		t.Fatal("expired prefetch was retained or interrupted the active reply")
	}
}

func TestMergedAideTimingFollowsLatestAudio(t *testing.T) {
	first := aideRequest{id: 1, via: "chat", queuedAt: time.Now()}
	withVoice := mergeRequests(first, aideRequest{id: 2, captureID: 5, via: "voice"})
	withMoreVoice := mergeRequests(withVoice, aideRequest{id: 3, captureID: 8, via: "voice"})
	merged := mergeRequests(withMoreVoice, aideRequest{id: 4, via: "chat"})
	if merged.captureID != 8 || merged.id != first.id || merged.expiresAt() != first.expiresAt() {
		t.Fatalf("merged request lost its latest audio or original deadline: %+v", merged)
	}
}
