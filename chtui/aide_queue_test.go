package main

import (
	"strings"
	"testing"
	"time"
)

func TestNextReplyIsPreparedWhileOnePlays(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	enableTestAide(t, &m)
	l.muted = true // queue without starting
	m.enqueueAide(RoomUser{UserID: 1, Name: "Ada"}, "joke please", "chat")
	m.enqueueAide(RoomUser{UserID: 2, Name: "Bob"}, "what time is it", "chat")
	l.muted = false
	m.nextGreeting()
	g := &l.greetings
	if g.job == nil || g.prep == nil || g.job.user.Name != "Ada" || g.prep.user.Name != "Bob" {
		t.Fatalf("both replies should be in preparation: job=%v prep=%v", g.job, g.prep)
	}
	prep := g.prep
	// Bob's answer finishes first; it waits for Ada's to play.
	m.greetingReady(greetingReadyMsg{l: l, job: prep, audio: greetingWAV([]byte{0, 1}), text: "Noon.", reply: &aideReply{Text: "Noon."}})
	if prep.result == nil || g.job.playing {
		t.Fatal("prepared reply should be held, not played")
	}
	head := g.job
	m.greetingReady(greetingReadyMsg{l: l, job: head, audio: greetingWAV([]byte{0, 1}), text: "Ha.", reply: &aideReply{Text: "Ha."}})
	if !head.playing {
		t.Fatal("first reply did not play")
	}
	m.audioEvent(AudioEvent{Type: "greeting-ended", ID: head.id, Completed: true})
	g.notBefore = time.Time{}
	m.nextGreeting()
	if g.job != prep || !prep.playing || g.prep != nil {
		t.Fatal("prepared reply should play right away")
	}
}

func TestNewMessageFoldsIntoAnswerBeingPrepared(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	enableTestAide(t, &m)
	ada := RoomUser{UserID: 1, Name: "Ada"}
	m.enqueueAide(ada, "what's the capital of Peru", "voice")
	m.nextGreeting()
	first := l.greetings.job
	if first == nil {
		t.Fatal("not started")
	}
	m.enqueueAide(ada, "and its population", "voice")
	if l.greetings.job == first {
		t.Fatal("stale answer kept preparing")
	}
	var all []string
	if j := l.greetings.job; j != nil {
		all = append(all, j.request.text)
	}
	for _, q := range l.aide.queue {
		all = append(all, q.text)
	}
	if len(all) != 1 || all[0] != "what's the capital of Peru\nand its population" {
		t.Fatalf("messages not merged into one answer: %q", all)
	}
}

func TestLateMessageDoesNotRestartTheAnswer(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	enableTestAide(t, &m)
	ada := RoomUser{UserID: 1, Name: "Ada"}
	m.queueAide(aideRequest{user: ada, text: "what's the capital of Peru", via: "voice", queuedAt: time.Now().Add(-aideFoldWindow - time.Second)})
	m.nextGreeting()
	first := l.greetings.job
	if first == nil {
		t.Fatal("not started")
	}
	m.enqueueAide(ada, "are you there", "voice")
	if l.greetings.job != first {
		t.Fatal("an answer well under way was restarted")
	}
	if len(l.aide.queue)+btoi(l.greetings.prep != nil) != 1 {
		t.Fatalf("late message lost: %d queued", len(l.aide.queue))
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestStaleRequestsAreDroppedAndXClears(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	l.muted = true
	m.enqueueAide(RoomUser{UserID: 1, Name: "Ada"}, "old question", "chat")
	l.aide.queue[0].queuedAt = time.Now().Add(-3 * time.Minute)
	m.enqueueAide(RoomUser{UserID: 2, Name: "Bob"}, "fresh question", "chat")
	if req, ok := m.popAide(); !ok || req.user.Name != "Bob" {
		t.Fatalf("stale request answered: %+v", req)
	}
	if !strings.Contains(strings.Join(l.log, "\n"), "moment has passed") {
		t.Fatal("drop not logged")
	}
	m.enqueueAide(RoomUser{UserID: 3, Name: "Cy"}, "one", "chat")
	s.wakes = map[int64]*voiceWake{7: {}}
	m.clearAide()
	if len(l.aide.queue) != 0 || len(s.wakes) != 0 || !strings.Contains(m.note, "Cleared 2") {
		t.Fatalf("not cleared: %q %d", m.note, len(l.aide.queue))
	}
}

func TestRealRequestReplacesChime(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	enableTestAide(t, &m)
	l.muted = true
	l.aide.queue = []aideRequest{{via: "chime", user: RoomUser{Name: "the room"}, queuedAt: time.Now()}}
	m.enqueueAide(RoomUser{UserID: 1, Name: "Ada"}, "hi", "voice")
	if len(l.aide.queue) != 1 || l.aide.queue[0].via != "voice" {
		t.Fatalf("chime not dropped: %+v", l.aide.queue)
	}
}

func TestStopByVoice(t *testing.T) {
	wake := spokenUsername("milo")
	for _, text := range []string{"Milo stop", "Milo, shut up!", "okay Milo that's enough", "hey milo stop talking please", "Milo, നിർത്തൂ", "നിർത്തു, Milo"} {
		if !isStopRequest(text, wake) {
			t.Errorf("%q should stop Aide", text)
		}
	}
	for _, text := range []string{"Milo stop the music and tell a joke", "Milo how do I stop smoking", "Milo, പാട്ട് നിർത്തിയത് എന്തിന്?", "Meera, Milo stop", "“Milo, നിർത്തൂ”", "Aide, stop", "Mil, stop"} {
		if isStopRequest(text, wake) {
			t.Errorf("%q is a request, not a stop", text)
		}
	}
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	l.muted = true
	m.enqueueAide(RoomUser{UserID: 2, Name: "Bob"}, "long story", "chat")
	m.voiceHeard(transcriptMsg{l: l, s: s, uid: 9, speaker: "Ada", text: "tester stop", seconds: 1})
	if len(l.aide.queue) != 0 || len(s.wakes) != 0 {
		t.Fatal("voice stop did not clear the queue")
	}
}

func TestNewVoiceTurnRequiresTheUsernameAfterAReply(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	s.replyTo, s.replyEnded = RoomUser{UserID: 7, Name: "Ada"}, time.Now()
	m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: "and what about tomorrow?", seconds: 2})
	if len(s.wakes) != 0 {
		t.Fatal("a new turn without the username opened a voice request")
	}
}

func TestVoiceCallWaitsWhileSpeakerContinues(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	l.muted = true
	m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, speaker: "Ada", text: "tester, what is the", seconds: 6})
	w := s.wakes[7]
	s.audioQueue = append(s.audioQueue, roomAudioChunk{uid: 7})
	m.voiceWakeDue(voiceWakeTickMsg{l: l, s: s, uid: 7, gen: w.gen})
	if s.wakes[7] == nil || len(l.aide.queue) != 0 {
		t.Fatal("queued before the rest of the sentence was heard")
	}
	s.audioQueue = nil
	l.levels[7] = 40
	m.voiceWakeDue(voiceWakeTickMsg{l: l, s: s, uid: 7, gen: w.gen})
	if s.wakes[7] == nil {
		t.Fatal("queued while the speaker is still talking")
	}
	delete(l.levels, 7)
	m.voiceWakeDue(voiceWakeTickMsg{l: l, s: s, uid: 7, gen: w.gen})
	if len(l.aide.queue) != 1 {
		t.Fatal("call never queued")
	}
}

func TestNameAfterTheQuestion(t *testing.T) {
	m, _ := greetingModel(t)
	m.client.sess.Username = "milo"
	l := m.sh.live
	s := enableTestAide(t, &m)
	l.muted = true
	hear := func(text string, at time.Time) {
		msg := transcriptMsg{l: l, s: s, uid: 7, speaker: "Ada", text: text, at: at, seconds: 2}
		msg.entry = s.history.addFrom("audio", msg.speaker, text, at, msg.uid)
		m.voiceHeard(msg)
	}
	s.history.addFrom("audio", "Ada", "I think it's Lima", time.Now().Add(-3*time.Second), 8)
	hear("what's the capital of Peru?", time.Now().Add(-4*time.Second))
	if len(s.wakes) != 0 {
		t.Fatal("a question without the name is not a call")
	}
	hear("Milo?", time.Now())
	w := s.wakes[7]
	if w == nil || strings.Join(w.parts, " ") != "what's the capital of Peru? Milo?" {
		t.Fatalf("earlier question not included: %+v", w)
	}
	if time.Until(w.deadline) > time.Second {
		t.Fatal("should not wait for a new question when one was already asked")
	}
	if !w.lookback || directVoiceCall(strings.Join(w.parts, " "), m.voiceUsername()) {
		t.Fatal("a call formed by lookback needs address confirmation")
	}
	delete(s.wakes, 7)

	// Once answered, a later bare name does not answer the same question again.
	l.aide.queue = nil
	s.replyTo, s.replyEnded = RoomUser{UserID: 7, Name: "Ada"}, time.Now()
	time.Sleep(5 * time.Millisecond)
	hear("Milo", time.Now())
	if w := s.wakes[7]; w == nil || len(w.parts) != 1 || time.Until(w.deadline) < 2*time.Second {
		t.Fatalf("bare name after a reply should wait for a new question: %+v", w)
	}
}
