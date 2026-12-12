package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestVoiceWakeRejectsUnrelatedNamesAndHandles(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	m.client.sess.Username, m.client.sess.Name = "nova_star42", "Nova Star"
	l.users = []RoomUser{{UserID: 7, Name: "Unrelated Speaker", FirstName: "Unrelated"}}
	for _, text := range []string{
		"Hey Aide", "എയ്ഡ്", "Unrelated", "Nofa Star42", "novastar42", "nova_star42ish",
		"Hey nova_star42-other, tell a joke", "Hey nova_star42.other, tell a joke", "Hey nova_star42_other, tell a joke",
	} {
		if m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: text}) != nil || len(s.wakes) != 0 {
			t.Errorf("%q woke the voice assistant", text)
		}
	}
	if m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: "Hey NOVA_STAR42, ഒരു തമാശ പറയൂ"}) == nil {
		t.Fatal("the exact username did not wake the voice assistant on the first transcript")
	}
	m.clearAide()
	m.client.sess.Username = ""
	if m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: "Hey Aide"}) != nil || len(s.wakes) != 0 {
		t.Fatal("a missing username enabled a fallback wake word")
	}
}

func TestVoiceWakeAcceptsFirstNameLastNameAndUsername(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	m.client.sess.Username, m.client.sess.Name = "itzmilo", ""
	var owner RoomUser
	if err := json.Unmarshal([]byte(`{"user_id":1,"name":"✨ milo middle emm 🎟","first_name":"milo"}`), &owner); err != nil {
		t.Fatal(err)
	}
	l.users = []RoomUser{owner}
	l.muted = true
	hint := m.transcriptHint()
	if !strings.Contains(hint, "itzmilo") || !strings.Contains(hint, "milo, emm") || strings.Contains(hint, "middle") {
		t.Fatalf("transcription hint didn't get the same wake names: %s", hint)
	}
	for _, text := range []string{"Milo", "Emm", "itzmilo", "Hey Emm, ഇന്നത്തെ സ്കോർ എന്താണ്?"} {
		s.history.addFrom("audio", "Ada", "I enjoyed the show.", time.Now().Add(-2*time.Second), 7)
		m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: text})
		w := s.wakes[7]
		if w == nil {
			t.Fatalf("%q did not open a voice turn", text)
		}
		m.voiceWakeDue(voiceWakeTickMsg{l: l, s: s, uid: 7, gen: w.gen})
		if len(l.aide.queue) != 1 || l.aide.queue[0].text != text {
			t.Fatalf("%q did not take the fast path: %+v", text, l.aide.queue)
		}
		m.clearAide()
	}
	if m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: "Hey middle"}) != nil {
		t.Fatal("the middle name woke the assistant")
	}
}

func TestAideSkipAndModes(t *testing.T) {
	for _, s := range []string{"SKIP", " skip.", "\"Skip\"", "*SKIP*"} {
		if !isAideSkip(s) {
			t.Errorf("%q should skip", s)
		}
	}
	if isAideSkip("skip to the chorus") {
		t.Error("a real answer must not skip")
	}
	if aideMode("voice") != "voice" || aideMode("chime") != "chime_in" || aideMode("local") != "chat" || aideMode("chat") != "chat" {
		t.Error("wrong modes")
	}
}

func TestVoiceCallIsHeldThenQueued(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	l.muted = true
	l.users = []RoomUser{{UserID: 7, Name: "Ada", Username: "ada"}}
	if m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: "nice weather today", seconds: 2}) != nil && len(s.wakes) > 0 {
		t.Fatal("ordinary speech started a call")
	}
	if m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: "Hey tester", seconds: 1}) == nil {
		t.Fatal("wake word not heard")
	}
	w := s.wakes[7]
	if w == nil || time.Until(w.deadline) < 2*time.Second {
		t.Fatal("a bare name should wait for the rest of the request")
	}
	m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: "what's the capital of Peru?", seconds: 2})
	if len(w.parts) != 2 || time.Until(w.deadline) > 2*time.Second {
		t.Fatalf("continuation not joined: %+v", w)
	}
	m.voiceWakeDue(voiceWakeTickMsg{l: l, s: s, uid: 7, gen: w.gen - 1})
	if len(l.aide.queue) != 0 {
		t.Fatal("a stale tick queued the call")
	}
	m.voiceWakeDue(voiceWakeTickMsg{l: l, s: s, uid: 7, gen: w.gen})
	if len(l.aide.queue) != 1 || l.aide.queue[0].via != "voice" || l.aide.queue[0].text != "Hey tester what's the capital of Peru?" || userLabel(l.aide.queue[0].user) != "Ada (@ada)" {
		t.Fatalf("voice call not queued: %+v", l.aide.queue)
	}
	if len(s.wakes) != 0 {
		t.Fatal("call not cleared")
	}
}

func TestAideIgnoresItsOwnVoice(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	s.speakingFrom, s.speakingTo = time.Now().Add(-5*time.Second), time.Now().Add(-2*time.Second)
	// Transcribed after the reply ended, but recorded while Aide was speaking.
	m.voiceHeard(transcriptMsg{l: l, s: s, uid: m.client.sess.UserID, at: time.Now().Add(-4 * time.Second), text: "tester here, hi everyone", seconds: 2})
	if len(s.wakes) != 0 {
		t.Fatal("Aide woke itself")
	}
	m.voiceHeard(transcriptMsg{l: l, s: s, uid: m.client.sess.UserID, at: time.Now(), text: "tester, one more thing", seconds: 2})
	if len(s.wakes) != 1 {
		t.Fatal("the owner could not call Aide after it finished")
	}
}

func TestVoiceStopClearsAnOpenTurnAndRejectsDelayedAudio(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	l.muted = true
	s.replyTo, s.replyEnded = RoomUser{UserID: 7, Name: "Ada"}, time.Now().Add(-5*time.Second)
	s.speakingFrom = time.Now().Add(-2 * time.Second)
	job := &greetingJob{request: &aideRequest{via: "voice"}, cancel: func() {}, playing: true}
	l.greetings.job = job

	hear := func(uid int64, text string, at time.Time) {
		m.voiceHeard(transcriptMsg{l: l, s: s, uid: uid, speaker: "Ada", at: at, text: text})
	}
	hear(7, "tester, one more thing", time.Now())
	if s.wakes[7] == nil {
		t.Fatal("expected an open voice turn")
	}
	m.enqueueAide(RoomUser{UserID: 8, Name: "Bob"}, "tell a story", "chat")
	hear(m.client.sess.UserID, "tester, നിർത്തൂ", time.Now())
	if len(s.wakes) != 0 || len(l.aide.queue) != 0 || l.greetings.job != nil {
		t.Fatal("stop did not clear the open turn, queued request, and playback")
	}
	if s.speakingTo.IsZero() {
		t.Fatal("canceled playback left the echo filter open")
	}
	hear(7, "tester, finish the story", s.voiceCleared.Add(-time.Second))
	hear(7, "and what happened next?", s.voiceCleared.Add(time.Second))
	if len(s.wakes) != 0 {
		t.Fatal("delayed audio or an old follow-up reopened the conversation")
	}
	hear(m.client.sess.UserID, "tester, tell a new story", s.speakingTo.Add(2*time.Second))
	if len(s.wakes) != 1 {
		t.Fatal("a fresh call from the owner should work after the echo guard")
	}
}

func TestVoiceStopAcrossChunks(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	l.muted = true
	m.enqueueAide(RoomUser{UserID: 8, Name: "Bob"}, "tell a story", "chat")
	s.history.addFrom("audio", "Ada", "Earlier room speech.", time.Now().Add(-time.Second), 7)
	m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: "tester"})
	m.voiceHeard(transcriptMsg{l: l, s: s, uid: 8, text: "നിർത്തു"})
	if len(l.aide.queue) != 1 {
		t.Fatal("a different speaker completed the stop")
	}
	m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: "നിർത്തു"})
	if len(s.wakes) != 0 || len(l.aide.queue) != 0 {
		t.Fatal("the split stop command did not clear the wake and queue")
	}
}

func TestCappedVoiceStopWaitsForTheSpeaker(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	m.enqueueAide(RoomUser{UserID: 8, Name: "Bob"}, "tell a story", "chat")
	m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: "tester, stop", at: time.Now().Add(-2 * wakeHardCap)})
	if len(l.aide.queue) != 1 {
		t.Fatal("stale audio cleared newer work")
	}
	m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: "tester, നിർത്തൂ", seconds: 6, at: time.Now().Add(-6 * time.Second)})
	w := s.wakes[7]
	if w == nil || len(l.aide.queue) != 1 {
		t.Fatal("a capped stop should wait for the rest of the audio")
	}
	l.levels[7] = 80
	m.voiceWakeDue(voiceWakeTickMsg{l: l, s: s, uid: 7, gen: w.gen})
	if len(l.aide.queue) != 1 {
		t.Fatal("stop cleared playback before the speaker finished")
	}
	delete(l.levels, 7)
	m.voiceWakeDue(voiceWakeTickMsg{l: l, s: s, uid: 7, gen: w.gen})
	if len(l.aide.queue) != 0 || len(s.wakes) != 0 {
		t.Fatal("the capped stop did not clear waiting work after the speaker finished")
	}
}

func TestDelayedPlaybackAudioDoesNotStartAnotherReply(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	uid := m.client.sess.UserID
	now := time.Now()
	s.startVoicePlayback(now.Add(-12 * time.Second))
	s.speakingTo = now.Add(-6 * time.Second)
	s.startVoicePlayback(now)
	m.transcriptReceived(transcriptMsg{l: l, s: s, uid: uid, at: now.Add(-10 * time.Second),
		text: "tester, tell a story", seconds: 2})
	if len(s.wakes) != 0 || len(s.history.Log) != 0 {
		t.Fatal("delayed audio from the previous reply entered the voice pipeline")
	}
}

func TestVoiceWakeDeadlineDoesNotSlidePastHardCap(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: "tester, what is the"})
	w := s.wakes[7]
	w.first = time.Now().Add(-wakeHardCap + 100*time.Millisecond)
	m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: "score for that game?", seconds: 6})
	if cap := w.first.Add(wakeHardCap); w.deadline.After(cap) {
		t.Fatalf("continuation moved the wake deadline past the cap by %s", w.deadline.Sub(cap))
	}
}

func TestChimePacing(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	l.muted = true
	if !s.chime {
		t.Fatal("chime-in should start enabled")
	}
	m.toggleChime()
	m.toggleChime()
	if !s.chime {
		t.Fatal("chime not enabled")
	}
	for i := range 4 {
		s.history.add("audio", "Ada (@ada)", "line "+string(rune('a'+i)), time.Now())
	}
	m.maybeChime(0)
	if len(l.aide.queue) != 0 {
		t.Fatal("chimed right after enabling")
	}
	s.lastChimeCheck = time.Now().Add(-chimeCheckEvery)
	m.maybeChime(0)
	if len(l.aide.queue) != 1 || l.aide.queue[0].via != "chime" {
		t.Fatalf("expected one chime: %+v", l.aide.queue)
	}
	l.aide.queue = nil
	s.lastChimeCheck = time.Now().Add(-chimeCheckEvery)
	m.maybeChime(0)
	if len(l.aide.queue) != 0 {
		t.Fatal("chimed again without new conversation")
	}
	s.lastReplyAt = time.Now()
	for range 4 {
		s.history.add("chat", "Bob (@bob)", "more", time.Now())
	}
	m.maybeChime(0)
	if len(l.aide.queue) != 0 {
		t.Fatal("chimed right after its own reply")
	}
	m.toggleChime()
	if s.chime || !strings.Contains(m.note, "chime-in off") {
		t.Fatal("chime not disabled")
	}
}

func TestSkippedVoiceCallIsQuiet(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	_ = s
	job := &greetingJob{id: "9", user: RoomUser{Name: "Ada", Username: "ada"}, request: &aideRequest{via: "voice"}, cancel: func() {}}
	l.greetings.job = job
	m.greetingReady(greetingReadyMsg{l: l, job: job, err: errAideSkip})
	if l.greetings.job != nil {
		t.Fatal("skipped call still pending")
	}
	if !strings.Contains(strings.Join(l.log, "\n"), "stayed quiet") {
		t.Fatalf("skip not logged: %q", l.log)
	}
	if !errors.Is(errAideSkip, errAideSkip) {
		t.Fatal()
	}
}

func TestChimeInStartsWithNewRoomConversation(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	l.muted = true
	now := time.Now()
	for range 4 {
		s.history.add("audio", "Ada", "A line from earlier", now)
	}
	s.chimeFrom = s.history.nextID
	for range 4 {
		s.history.add("chat", "Ada", "A backfilled line", s.started.Add(-time.Second))
	}
	m.maybeChime(0)
	if len(l.aide.queue) != 0 {
		t.Fatal("earlier lines triggered a chime")
	}
	for range 4 {
		s.history.add("audio", "Ada", "A fresh line", now)
	}
	m.maybeChime(0)
	if len(l.aide.queue) != 1 || l.aide.queue[0].via != "chime" {
		t.Fatal("fresh room talk did not trigger a chime decision")
	}
	m.toggleChime()
	if len(l.aide.queue) != 0 {
		t.Fatal("turning chime-in off left a chime queued")
	}
	m.toggleAide()
	s = enableTestAide(t, &m)
	if s.chime {
		t.Fatal("cycling AI voice should keep chime-in off in this room")
	}
}

func TestChimeCooldownDependsOnAudiblePlayback(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	l.muted = true
	addLines := func() {
		s.history.add("audio", "Ada", "That is a setup.", time.Now())
		s.history.add("audio", "Bob", "And this is a punchline.", time.Now())
	}
	addLines()
	m.maybeChime(0)
	if len(l.aide.queue) != 1 {
		t.Fatal("two fresh lines did not open a chime")
	}
	// A skipped candidate generated no playback.
	l.aide.queue = nil
	addLines()
	m.maybeChime(0)
	if len(l.aide.queue) != 0 {
		t.Fatal("evaluated a second candidate immediately")
	}
	s.lastChimeCheck = time.Now().Add(-chimeCheckEvery)
	m.maybeChime(0)
	if len(l.aide.queue) != 1 {
		t.Fatal("a skipped candidate used the spoken cooldown")
	}
	req := l.aide.queue[0]
	l.aide.queue = nil
	l.greetings.job = &greetingJob{id: "chime", request: &req}
	now := time.Now().Truncate(time.Millisecond)
	m.audioEvent(AudioEvent{Type: "greeting-started", ID: "chime", AtMS: now.UnixMilli()})
	if !s.lastChime.Equal(now) {
		t.Fatal("actual playback did not start the cooldown")
	}
	l.greetings.job = nil
	s.lastChimeCheck = now.Add(-chimeCheckEvery)
	addLines()
	m.maybeChime(0)
	if len(l.aide.queue) != 0 {
		t.Fatal("another chime queued during the spoken cooldown")
	}
}
