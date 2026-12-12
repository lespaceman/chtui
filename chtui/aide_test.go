package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func enableTestAide(t *testing.T, m *model) *aideSession {
	t.Helper()
	m.toggleAide()
	s := m.sh.live.aide.session
	t.Cleanup(s.cancel)
	// Start tests from empty memory; TestAideRecordsRoomSnapshotAndRoster
	// covers the room snapshot written on enable.
	s.history = roomHistory{}
	return s
}

func TestAideMention(t *testing.T) {
	for _, tc := range []struct {
		input, want string
		tagged      bool
	}{
		{"@nova_star tell a joke", "tell a joke", true},
		{"@Nova_Star: say happy birthday", "say happy birthday", true},
		{"what is gravity @nova_star?", "what is gravity", true},
		{"@nova_star", "", true},
		{"@aide tell a joke", "", false},
		{"@nova_starbot tell a joke", "", false},
		{"@nova_star.com", "", false},
		{"mail@nova_star.com", "", false},
		{"@nova_stax hi", "", false},
	} {
		t.Run(tc.input, func(t *testing.T) {
			got, ok := aidePrompt(tc.input, aideHandle("nova_star"))
			if got != tc.want || ok != tc.tagged {
				t.Fatalf("%q %v", got, ok)
			}
		})
	}
}

func TestVoiceWithoutUsernameUsesLocalComposerOnly(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	l.muted = true
	m.client.sess.Username = ""
	m.aideChatReceived(aideChatMsg{l: l, session: s})
	m.aideChatReceived(aideChatMsg{l: l, session: s, messages: []roomMessage{
		{ID: "generic", User: RoomUser{UserID: 7, Name: "Ada"}, Text: "@aide tell a joke", Created: time.Now()},
		{ID: "ordinary", User: RoomUser{UserID: 7, Name: "Ada"}, Text: "tell a joke", Created: time.Now()},
	}})
	if len(l.aide.queue) != 0 || aideHandle("bad handle") != "" {
		t.Fatal("chat without a usable handle started a reply")
	}
	m.askAide()
	if m.input.Value() != "" {
		t.Fatalf("composer has an invented handle: %q", m.input.Value())
	}
	m.input.SetValue("tell a joke")
	m.submitAide()
	if len(l.aide.queue) != 1 || l.aide.queue[0].text != "tell a joke" {
		t.Fatalf("local composer did not accept the request: %+v", l.aide.queue)
	}
}

func TestAideChatBaselineDeduplicationAndListeners(t *testing.T) {
	m, _ := greetingModel(t)
	s := enableTestAide(t, &m)
	l := m.sh.live
	old := roomMessage{ID: "old", User: RoomUser{UserID: 10, Name: "Old"}, Text: "@tester old request"}
	m.aideChatReceived(aideChatMsg{l: l, session: s, messages: []roomMessage{old}})
	if len(l.aide.queue) != 0 || l.greetings.job != nil {
		t.Fatal("replayed chat history")
	}
	l.muted = true
	first := roomMessage{ID: "first", User: RoomUser{UserID: 501, Name: "Listener"}, Text: "@tester say hello", Created: time.Now()}
	second := roomMessage{ID: "second", User: RoomUser{UserID: 502, Name: "Speaker", IsSpeaker: true}, Text: "@tester tell a joke", Created: time.Now()}
	page := []roomMessage{second, first, old}
	m.aideChatReceived(aideChatMsg{l: l, session: s, messages: append([]roomMessage{}, page...)})
	m.aideChatReceived(aideChatMsg{l: l, session: s, messages: append([]roomMessage{}, page...)})
	if len(l.aide.queue) != 2 || l.aide.queue[0].user.UserID != 501 || l.aide.queue[1].user.UserID != 502 {
		t.Fatalf("wrong queue: %+v", l.aide.queue)
	}
	if l.hasUser(501) {
		t.Fatal("fixture should be a new listener")
	}
	l.muted = false
	if m.nextGreeting() == nil || l.greetings.job.request == nil {
		t.Fatal("listener request not scheduled")
	}
	defer l.greetings.job.cancel()
}

func TestAideChatPaginationAndGETContract(t *testing.T) {
	m, _ := greetingModel(t)
	s := enableTestAide(t, &m)
	s.initialized, s.loading = true, false
	s.seen["old"] = true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/get_channel_messages" || r.URL.Query().Get("channel") != m.sh.live.room.Channel || r.URL.Query().Get("is_chronological_order") != "0" {
			t.Error("wrong room chat request")
		}
		if r.Header.Get("Authorization") != "Token test-token" {
			t.Error("missing auth")
		}
		if r.URL.Query().Get("next_cursor") == "" {
			fmt.Fprint(w, `{"messages":[{"message_id":"new2","message":"@room_owner joke","user_profile":{"user_id":52,"name":"Listener"}}],"next_cursor":"page 2"}`)
		} else {
			if r.URL.Query().Get("next_cursor") != "page 2" {
				t.Error("cursor not encoded correctly")
			}
			fmt.Fprint(w, `{"messages":[{"message_id":"new1","message":"@room_owner hello","user_profile":{"user_id":51,"name":"Listener"}},{"message_id":"old"}],"next_cursor":null}`)
		}
	}))
	defer server.Close()
	m.client = newClient(server.URL)
	m.client.sess = &Session{UserID: 1, Username: "room_owner", Token: "test-token"}
	cmd := m.loadAideChat()
	if cmd == nil || m.loadAideChat() != nil {
		t.Fatal("polls should be serialized")
	}
	msg := cmd().(aideChatMsg)
	if msg.err != nil || len(msg.messages) != 2 || msg.messages[0].ID != "new2" || msg.messages[1].ID != "new1" {
		t.Fatalf("wrong pagination: %+v", msg)
	}
	m.sh.live.muted = true
	m.aideChatReceived(msg)
	if len(m.sh.live.aide.queue) != 2 || m.sh.live.aide.queue[0].text != "hello" {
		t.Fatal("requests not ordered oldest first")
	}
}

func TestAideIgnoresStalePollAndCanceledResults(t *testing.T) {
	m, commands := greetingModel(t)
	old := enableTestAide(t, &m)
	l := m.sh.live
	if err := m.enqueueAide(RoomUser{UserID: 50, Name: "Ada"}, "tell a joke", "local"); err != nil {
		t.Fatal(err)
	}
	m.nextGreeting()
	job := l.greetings.job
	m.toggleAide()
	if old.ctx.Err() == nil {
		t.Fatal("poll context not canceled")
	}
	if len(l.aide.queue) != 0 || l.greetings.job != nil {
		t.Fatal("disable left work pending")
	}
	m.greetingReady(greetingReadyMsg{l: l, job: job, audio: greetingWAV([]byte{0, 0}), text: "late"})
	if strings.Contains(commands.String(), "greeting {") {
		t.Fatal("late audio played")
	}
	m.toggleAide()
	t.Cleanup(l.aide.session.cancel)
	m.aideChatReceived(aideChatMsg{l: l, session: old, messages: []roomMessage{{ID: "late", User: RoomUser{UserID: 50}, Text: "@tester late"}}})
	if l.aide.session.initialized || len(l.aide.queue) != 0 {
		t.Fatal("stale session changed new session")
	}
}

func TestAideSharesAudioButHasIndependentToggle(t *testing.T) {
	m, commands := greetingModel(t)
	l := m.sh.live
	m.toggleGreetings()
	enableTestAide(t, &m)
	if err := m.enqueueAide(RoomUser{UserID: 501, Name: "Ada"}, "say hello", "local"); err != nil {
		t.Fatal(err)
	}
	m.nextGreeting()
	job := l.greetings.job
	m.toggleGreetings()
	if l.greetings.job != job || !l.aide.enabled() {
		t.Fatal("greeting toggle canceled Aide")
	}
	m.greetingReady(greetingReadyMsg{l: l, job: job, audio: greetingWAV([]byte{0, 0}), text: "hello"})
	if !job.playing {
		t.Fatal("Aide did not play with greetings off")
	}
	if m.nextGreeting() != nil {
		t.Fatal("overlapping playback")
	}
	m.toggleAide()
	if !strings.Contains(commands.String(), "greeting-stop\n") {
		t.Fatal("Aide off did not stop playback")
	}
}

func TestAideMuteRequeuesGenerationAndLeaveCancelsPolling(t *testing.T) {
	m, _ := greetingModel(t)
	s := enableTestAide(t, &m)
	m.enqueueAide(RoomUser{UserID: 501, Name: "Ada"}, "what is gravity?", "local")
	m.nextGreeting()
	m.audioEvent(AudioEvent{Type: "muted", Muted: true})
	if len(m.sh.live.aide.queue) != 1 || m.sh.live.greetings.job != nil {
		t.Fatal("mute lost pending request")
	}
	m.sh.live.greetings.notBefore = time.Time{}
	m.audioEvent(AudioEvent{Type: "muted", Muted: false})
	if m.sh.live.greetings.job == nil {
		t.Fatal("unmute did not resume")
	}
	m.leave(false)
	if s.ctx.Err() == nil || m.sh.live.greetings.job != nil || m.sh.live.aide.enabled() {
		t.Fatal("leave did not stop Aide")
	}
}

func TestAideFailedPollDoesNotAdvanceBaseline(t *testing.T) {
	m, _ := greetingModel(t)
	s := enableTestAide(t, &m)
	m.aideChatReceived(aideChatMsg{l: m.sh.live, session: s, err: fmt.Errorf("network")})
	if s.initialized || s.loading {
		t.Fatal("failed baseline blocked polling")
	}
	if len(s.seen) != 0 {
		t.Fatal("failed poll advanced cursor")
	}
}

func TestAideQueueLimitsAndLocalComposer(t *testing.T) {
	m, _ := greetingModel(t)
	enableTestAide(t, &m)
	m.sh.live.muted = true
	next, _ := m.Update(tea.KeyPressMsg{Code: '@', Text: "@"})
	m = next.(model)
	if m.screen != scrAide || m.input.Value() != "@tester " {
		t.Fatal("composer did not open")
	}
	m.input.SetValue("@tester tell a joke")
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(model)
	if m.screen != scrLive || len(m.sh.live.aide.queue) != 1 {
		t.Fatal("composer did not queue request")
	}
	if m.enqueueAide(RoomUser{}, "", "local") == nil || m.enqueueAide(RoomUser{}, strings.Repeat("a", 2001), "local") == nil {
		t.Fatal("bad request accepted")
	}
	// One person's messages merge into one request rather than filling the queue.
	m.enqueueAide(RoomUser{UserID: 500, Name: "Ada"}, "tell a joke", "chat")
	m.enqueueAide(RoomUser{UserID: 500, Name: "Ada"}, "a short one", "voice")
	if q := m.sh.live.aide.queue; len(q) != 2 || q[1].parts != 2 || q[1].text != "tell a joke\na short one" || q[1].via != "chat" {
		t.Fatalf("same asker not merged: %+v", q)
	}
	for i := int64(1); len(m.sh.live.aide.queue) < 20; i++ {
		m.enqueueAide(RoomUser{UserID: 1000 + i, Name: "Guest"}, "another joke", "chat")
	}
	if m.enqueueAide(RoomUser{UserID: 9999, Name: "Late"}, "overflow", "chat") == nil {
		t.Fatal("unbounded queue")
	}
	if m.enqueueAide(RoomUser{UserID: 500, Name: "Ada"}, "one more", "chat") != nil {
		t.Fatal("someone already waiting can still add to their request")
	}
}

func TestAideGeneralAnswerUsesLongerSpeechLimit(t *testing.T) {
	reply := "Ada, " + strings.TrimSpace(strings.Repeat("A useful explanation. ", 15))
	server := realtimeTestServer(t, []map[string]any{
		{"type": "response.output_audio.delta", "delta": base64.StdEncoding.EncodeToString([]byte{0, 1})},
		{"type": "response.output_audio_transcript.delta", "delta": reply},
		{"type": "response.done", "response": map[string]string{"status": "completed"}},
	}, aideSpeechInstructions)
	defer server.Close()
	responses := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(aideTestResponse(reply, false))
	}))
	defer responses.Close()
	ai := &openAIGreeter{key: "test-key", endpoint: "ws" + strings.TrimPrefix(server.URL, "http"), responsesURL: responses.URL, model: "test", voice: "marin"}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	wav, text, err := ai.answer(ctx, aideRequest{user: RoomUser{Name: "Ada"}, text: "Explain gravity"})
	if err != nil || text.Text != reply || len(wav) != 46 {
		t.Fatalf("answer: %q %v", text.Text, err)
	}
}

func TestVoiceTimeoutAllowsLongerAideReply(t *testing.T) {
	m, commands := greetingModel(t)
	if err := m.sh.live.stream.PlayGreeting(greetingPlayback{ID: "aide"}, greetingWAV(make([]byte, 48000*30))); err != nil {
		t.Fatal(err)
	}
	var request struct {
		Timeout int `json:"timeout_ms"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(commands.String(), "greeting "))), &request); err != nil {
		t.Fatal(err)
	}
	if request.Timeout != 37000 {
		t.Fatalf("timeout=%d", request.Timeout)
	}
}

func TestAideChatUsesAccountHandle(t *testing.T) {
	m, _ := greetingModel(t)
	m.client.sess.Username = "nova_star"
	s := enableTestAide(t, &m)
	l := m.sh.live
	m.aideChatReceived(aideChatMsg{l: l, session: s})
	l.muted = true
	msgs := []roomMessage{
		{ID: "b", User: RoomUser{UserID: 502, Name: "B"}, Text: "@nova_star tell a joke", Created: time.Now()},
		{ID: "a", User: RoomUser{UserID: 501, Name: "A"}, Text: "@aide say hello", Created: time.Now()},
	}
	m.aideChatReceived(aideChatMsg{l: l, session: s, messages: msgs})
	if len(l.aide.queue) != 1 || l.aide.queue[0].user.UserID != 502 || l.aide.queue[0].text != "tell a joke" {
		t.Fatalf("wrong queue: %+v", l.aide.queue)
	}
	m.askAide()
	if m.input.Value() != "@nova_star " {
		t.Fatalf("request box prefilled with %q", m.input.Value())
	}
}
