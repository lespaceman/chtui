package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestContextProfileRoomReplay(t *testing.T) {
	t.Setenv("CHTUI_AIDE_PROFILE", "context")
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	m.client.sess.Username, m.client.sess.Name = "itzmilo", "milo emm"
	l.users = []RoomUser{{UserID: 1, Name: "milo emm", FirstName: "milo"}, {UserID: 7, Name: "Aide Odinson"}}
	l.muted = true // Keep prepared audio off the test stream.
	now := time.Now()
	l.visitStarted = now.Add(-time.Minute)
	s.started = l.visitStarted
	play := func(text string, at time.Time) {
		e := s.history.addFrom("audio", "Aide Odinson", text, at, 7)
		m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: text, entry: e, at: at, lastVoice: at.Add(time.Second), endReason: "quiet"})
	}
	commit := func(action roomAction, want string) aideRequest {
		t.Helper()
		w := s.wakes[7]
		if w == nil {
			t.Fatal("expected a voice candidate")
		}
		m.voiceWakeDue(voiceWakeTickMsg{l: l, s: s, uid: 7, gen: w.gen})
		if len(l.aide.queue) != 1 {
			t.Fatalf("expected one request, got %d", len(l.aide.queue))
		}
		req := l.aide.queue[0]
		if req.action != action || !strings.Contains(req.text, want) {
			t.Fatalf("unexpected request %#v", req)
		}
		l.aide.queue = nil
		return req
	}
	ended := now.Add(-4 * time.Second)
	s.finishExchange(aideRequest{user: RoomUser{UserID: 7}, via: "voice", text: "Can you read the transcript?"}, "I can give you a short recap.", ended)
	play("Give me the short recap, right, so.", now.Add(-3*time.Second))
	req := commit(roomRecap, "short recap")
	if req.exchange == nil || !strings.Contains(req.exchange.Reply, "short recap") {
		t.Fatal("request lost the offer")
	}

	s.invalidateExchange()
	s.replyTo, s.replyEnded = RoomUser{UserID: 7}, now.Add(-3*time.Second)
	play("Milo.", now.Add(-2*time.Second))
	play("Tell me what is in the room context.", now)
	commit(roomContents, "Milo. Tell me")

	play("Milo, can you read out the entire transcript?", now.Add(time.Second))
	w := s.wakes[7]
	m.voiceWakeDue(voiceWakeTickMsg{l: l, s: s, uid: 7, gen: w.gen})
	play("Whatever you have.", now.Add(4*time.Second))
	req = commit(roomRead, "Whatever you have")
	if req.revision != 2 {
		t.Fatalf("expected revision 2, got %d", req.revision)
	}

	play("Milo, can you just read the room context out loud, please?", now.Add(6*time.Second))
	req = commit(roomRead, "read the room context out loud")
	job, _ := m.startAideJob(req)
	defer job.cancel()
	if page := job.request.spokenPage; page == nil || !strings.Contains(page.text, "Aide Odinson: Give me the short recap") {
		t.Fatalf("expected an attributed readout, got %#v", page)
	}
}

func TestContextReadoutScopeAndCursor(t *testing.T) {
	t.Setenv("CHTUI_AIDE_PROFILE", "context")
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	now := time.Now()
	l.visitStarted = now.Add(-time.Minute)
	s.history.add("audio", "Earlier visitor", "old speech", now.Add(-time.Hour))
	s.history.add("request", "Private composer", "private words", now.Add(-30*time.Second))
	s.history.add("chat", "Ada", "first line", now.Add(-20*time.Second))
	s.history.add("audio", "Bo", strings.Repeat("middle ", 64)+"tail", now.Add(-10*time.Second))
	s.history.add("audio", "Someone", "read the room context", now)
	req := aideRequest{user: RoomUser{UserID: 7}, contextProfile: true, text: "read the room context", action: roomRead, startedVoice: now}
	m.prepareContextRequest(&req)
	p := req.spokenPage
	if !strings.HasPrefix(p.text, "Ada: first line") || strings.Contains(p.text, "private") || strings.Contains(p.text, "old speech") || strings.Contains(p.text, "read the room context") {
		t.Fatal(p.text)
	}
	m.prepareContextRequest(&aideRequest{user: RoomUser{UserID: 8}, action: roomContinue})
	if retry := s.readout.page(); retry.text != p.text {
		t.Fatal("the cursor advanced before playback completed")
	}
	s.finishExchange(req, p.text, now)
	next := s.readout.page()
	if next.text == p.text || len(strings.Fields(next.text)) > 80 {
		t.Fatalf("bad next page %q", next.text)
	}
	for s.readout.line < len(s.readout.lines) {
		next = s.readout.page()
		if next.line == s.readout.line && next.word == s.readout.word {
			t.Fatal("readout made no progress")
		}
		req.spokenPage = next
		s.finishExchange(req, next.text, now)
	}
	if !strings.Contains(next.text, "tail") {
		t.Fatal("truncated a long transcript entry")
	}
	m.clearAide()
	if s.readout != nil || s.exchange != nil {
		t.Fatal("stop left conversation state active")
	}
}

func TestContextRoomAnswerRequiresEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, output, want string
	}{
		{"grounded", `{"text":"Ada mentioned a sailboat.","ids":[5]}`, "Ada mentioned a sailboat."},
		{"invalid citation", `{"text":"An invented story.","ids":[99]}`, "One of the latest captured lines was from Ada: I saw a sailboat."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct{ Input string }
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || !strings.Contains(request.Input, "I saw a sailboat.") {
					t.Errorf("room evidence missing from request: %v", err)
				}
				json.NewEncoder(w).Encode(map[string]any{
					"status": "completed",
					"output": []any{map[string]any{"type": "message", "role": "assistant", "status": "completed", "content": []any{map[string]string{"type": "output_text", "text": tc.output}}}},
				})
			}))
			defer server.Close()
			g := openAIGreeter{responsesURL: server.URL}
			got := g.groundedRoomAnswer(context.Background(), aideRequest{
				text: "What is in the room context?", history: historySnapshot{Recent: []historyEntry{{ID: 5, Kind: "audio", Speaker: "Ada", Text: "I saw a sailboat."}}},
			})
			if got.Text != tc.want {
				t.Fatalf("got %q, want %q", got.Text, tc.want)
			}
		})
	}
}

func TestContextInventoryUsesCapturedLinesDirectly(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	now := time.Now()
	l.visitStarted = now.Add(-time.Minute)
	s.history.add("audio", "Ada", "I saw a sailboat this morning.", now.Add(-2*time.Second))
	s.history.add("audio", "Bo", "What is in the room context?", now.Add(-time.Second))
	req := aideRequest{text: "Milo, what's in the room context?", action: roomContents, startedVoice: now}
	m.prepareContextRequest(&req)
	if req.quickReply != "Ada said, “I saw a sailboat this morning.”" {
		t.Fatalf("unexpected fast answer %q", req.quickReply)
	}
	req = aideRequest{text: "What is in the room context about sailboats?", action: roomContents, startedVoice: now}
	m.prepareContextRequest(&req)
	if req.quickReply != "" || len(req.history.Recent) == 0 {
		t.Fatal("a qualified question lost its evidence-backed answer")
	}
}

func TestContextRoomFloorReplay(t *testing.T) {
	t.Setenv("CHTUI_AIDE_PROFILE", "context")
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	m.client.sess.Username, m.client.sess.Name = "itzmilo", "milo emm"
	l.users = []RoomUser{{UserID: 1, Name: "milo emm", FirstName: "milo"}, {UserID: 7, Name: "Ash King"}, {UserID: 8, Name: "Tangy"}}
	now := time.Now()

	for _, tc := range []struct {
		text  string
		yield bool
	}{
		{"Can I speak, Milo?", true},
		{"Milo, can I speak? Yeah, thank you.", true},
		{"Stop, stop, sorry, stop, Milo.", true},
		{"Hey Milo, stop.", true},
		{"Milo is taking too much time.", false},
		{"Ash said ‘stop Milo.’", false},
		{"Milo, why did you stop talking?", false},
		{"I stopped preparing after two months.", false},
	} {
		if got := m.requestsFloor(tc.text); got != tc.yield {
			t.Errorf("%q yield=%t, want %t", tc.text, got, tc.yield)
		}
	}
	l.users = append(l.users, RoomUser{UserID: 9, Name: "Milo George", FirstName: "Milo", Username: "milogeorge"})
	if m.requestsFloor("Can I speak, Milo?") || !m.requestsFloor("Can I speak, @itzmilo?") {
		t.Fatal("shared display name should require a unique handle")
	}
	l.users = l.users[:3]
	l.aide.queue = []aideRequest{{text: "an older reply"}}
	m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, text: "Can I speak, Milo?", at: now, seconds: 1})
	if len(l.aide.queue) != 0 || s.voiceCleared.IsZero() {
		t.Fatal("the floor request left queued replies")
	}
	for i, msg := range []struct {
		uid  int64
		text string
	}{
		{8, "So even I started preparing for UPSC and I stopped after two months because I realized."},
		{8, "That it's never gonna end."},
		{7, "Oh, you stopped. I studied it for like one year."},
		{7, "I need an extra hour. I was very slow with math."},
	} {
		at := now.Add(time.Duration(i+1) * time.Second)
		m.voiceHeard(transcriptMsg{l: l, s: s, uid: msg.uid, text: msg.text, at: at, seconds: 1})
	}
	if len(s.wakes) != 0 || len(l.aide.queue) != 0 {
		t.Fatal("human conversation opened an AI turn")
	}
}

func TestContextVoiceQueueDropsStaleAndRedundantCalls(t *testing.T) {
	t.Setenv("CHTUI_AIDE_PROFILE", "context")
	m, _ := greetingModel(t)
	l := m.sh.live
	enableTestAide(t, &m)
	at := time.Now()
	requester := RoomUser{UserID: 7, Name: "Ash"}
	voice := func(user RoomUser, text string, end time.Time, bare bool) aideRequest {
		return aideRequest{user: user, text: text, via: "voice", queuedAt: at, startedVoice: end.Add(-time.Second), lastVoice: end, bareVoice: bare}
	}
	m.queueAide(voice(requester, "Milo, how are you?", at.Add(-16*time.Second), false))
	if len(l.aide.queue) != 0 {
		t.Fatal("stale turn stayed queued")
	}
	m.queueAide(voice(requester, "Milo", at.Add(-2*time.Second), true))
	m.queueAide(voice(requester, "Milo", at.Add(-time.Second), true))
	if len(l.aide.queue) != 1 {
		t.Fatal("repeat produced another acknowledgment")
	}
	m.queueAide(voice(requester, "Milo, how are you?", at, false))
	m.queueAide(voice(RoomUser{UserID: 8, Name: "Tangy"}, "Hi, Milo", at, true))
	if len(l.aide.queue) != 1 || l.aide.queue[0].bareVoice || !l.aide.queue[0].expiresAt().Equal(at.Add(15*time.Second)) {
		t.Fatalf("wrong pending replies: %+v", l.aide.queue)
	}
}

func TestContextRecognizesADirectCallAfterAComment(t *testing.T) {
	for _, tc := range []struct {
		text   string
		direct bool
	}{
		{"Milo is still slower. Hello, Milo, can you hear me?", true},
		{"Aide. Milo, are you back?", true},
		{"Milo is taking too much time.", false},
		{"Ash said, “Hello, Milo, can you hear me?”", false},
		{"Hello, Zia, can you talk to Milo?", false},
		{"Milo is here. Hello, Milo. Zia, can you speak?", false},
	} {
		if got := directCallInSentence(tc.text, "milo"); got != tc.direct {
			t.Errorf("%q direct=%t, want %t", tc.text, got, tc.direct)
		}
	}
}

func TestContextDoesNotAnswerDirectionsToAnotherPerson(t *testing.T) {
	t.Setenv("CHTUI_AIDE_PROFILE", "context")
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	m.client.sess.Username = "itzmilo"
	l.users = []RoomUser{{UserID: 1, Name: "milo emm", FirstName: "milo"}}
	now := time.Now()
	s.exchange = &voiceExchange{uid: 7, ended: now.Add(-time.Second), Request: "Can you hear me?", Reply: "Yes."}
	m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, at: now, text: "Talk to Milo from your account."})
	if len(s.wakes) != 0 || len(l.aide.queue) != 0 {
		t.Fatal("a direction to another person opened a Aide turn")
	}
	if asksSomeoneElseToContactVoice("Hello, Milo, can you reply faster?", []string{"milo"}) {
		t.Fatal("a direct request was treated as a third-person reference")
	}
}
