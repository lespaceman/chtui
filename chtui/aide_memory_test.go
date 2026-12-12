package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestRoomTranscriptionUploadsOnlyAudio(t *testing.T) {
	wav := greetingWAV([]byte{0, 1, 2, 3})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("bad transcription request")
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
			return
		}
		defer r.MultipartForm.RemoveAll()
		if len(r.MultipartForm.Value) != 1 || r.FormValue("model") != "gpt-transcribe" {
			t.Error("extra context sent to transcription")
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		defer file.Close()
		data, _ := io.ReadAll(file)
		if header.Filename != "room.wav" || !bytes.Equal(data, wav) {
			t.Error("audio changed or local path leaked")
		}
		fmt.Fprint(w, `{"text":"Let's discuss our next trip."}`)
	}))
	defer server.Close()
	ai := &openAIGreeter{key: "test-key", transcriptionURL: server.URL}
	text, err := ai.transcribe(context.Background(), wav, "")
	if err != nil || text != "Let's discuss our next trip." {
		t.Fatalf("transcription: %q %v", text, err)
	}
}

func TestTranscriptQueueIsBoundedAndDisablingCancels(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
		close(stopped)
	}))
	defer server.Close()
	m, commands := greetingModel(t)
	s := enableTestAide(t, &m)
	m.greeter.transcriptionURL = server.URL
	ev := AudioEvent{Type: "transcript-audio", ID: s.id, Data: base64.StdEncoding.EncodeToString(greetingWAV([]byte{0, 1})), StartedMS: time.Now().UnixMilli()}
	cmd := m.roomAudio(ev)
	if cmd == nil || len(s.transcribing) == 0 {
		t.Fatal("transcription not queued")
	}
	for range 20 {
		m.roomAudio(ev)
	}
	if len(s.audioQueue) != 12 {
		t.Fatal("audio backlog is unbounded")
	}
	result := make(chan tea.Msg, 1)
	go func() { result <- cmd() }()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("transcription did not start")
	}
	m.stopAide()
	if !strings.Contains(commands.String(), "transcript off\n") {
		t.Fatal("worker capture was not disabled")
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("upload was not canceled")
	}
	select {
	case msg := <-result:
		if m.transcriptReceived(msg.(transcriptMsg)) != nil {
			t.Fatal("stale transcription restarted work")
		}
	case <-time.After(time.Second):
		t.Fatal("transcription command stuck")
	}
	if m.sh.live.aide.session != nil {
		t.Fatal("session memory survived disabling")
	}
	if m.roomAudio(ev) != nil {
		t.Fatal("disabled Aide accepted room audio")
	}
}

func TestTranscriptRejectsOldSessionsAndInvalidAudio(t *testing.T) {
	m, _ := greetingModel(t)
	s := enableTestAide(t, &m)
	for _, ev := range []AudioEvent{
		{Type: "transcript-audio", ID: "old", Data: base64.StdEncoding.EncodeToString(greetingWAV([]byte{1, 2}))},
		{Type: "transcript-audio", ID: s.id, Data: "not base64"},
		{Type: "transcript-audio", ID: s.id, Data: base64.StdEncoding.EncodeToString([]byte("local-file-path"))},
		{Type: "transcript-audio", ID: s.id, Data: strings.Repeat("a", 1100001)},
	} {
		if m.roomAudio(ev) != nil || len(s.audioQueue) != 0 || len(s.transcribing) != 0 {
			t.Fatal("invalid audio scheduled an upload")
		}
	}
	m.transcriptReceived(transcriptMsg{l: &live{}, s: s, text: "from another room"})
	for _, e := range s.history.Recent {
		if e.Text == "from another room" {
			t.Fatal("room history leaked across rooms")
		}
	}
}

func TestCompactionIsToolFreeAndKeepsRecentAndArrivingTurns(t *testing.T) {
	m, _ := greetingModel(t)
	s := enableTestAide(t, &m)
	for i := 0; i < 40; i++ {
		s.history.add("audio", "Room audio", fmt.Sprintf("turn %d", i), time.Now())
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if len(body["tools"].([]any)) != 0 || body["tool_choice"] != "none" || body["store"] != false {
			t.Error("summarizer has tools or persistent storage")
		}
		var context historySnapshot
		json.Unmarshal([]byte(body["input"].(string)), &context)
		if len(context.Recent) != 28 || context.Recent[0].Text != "turn 0" || context.Recent[27].Text != "turn 27" {
			t.Error("wrong compaction prefix")
		}
		json.NewEncoder(w).Encode(aideTestResponse("The room discussed travel plans.", false))
	}))
	defer server.Close()
	m.greeter.responsesURL = server.URL
	cmd := m.compactAideHistory()
	if cmd == nil || m.compactAideHistory() != nil {
		t.Fatal("missing or overlapping compaction")
	}
	s.history.add("chat", "Ada", "new arrival during compaction", time.Now())
	msg := cmd().(compactHistoryMsg)
	if msg.err != nil {
		t.Fatal(msg.err)
	}
	m.historyCompacted(msg)
	if s.history.Summary != "The room discussed travel plans." || len(s.history.Recent) != 13 || s.history.Recent[0].Text != "turn 28" || s.history.Recent[12].Text != "new arrival during compaction" {
		t.Fatal("compaction lost recent or new turns")
	}
	if m.compactAideHistory() != nil {
		t.Fatal("compaction ignored its interval")
	}
	s.history.lastCompact = time.Now().Add(-3 * time.Minute)
	if m.compactAideHistory() == nil {
		t.Fatal("periodic compaction did not run")
	}
}

func TestHistoryFailureIsBoundedAndDoesNotEraseConversation(t *testing.T) {
	m, _ := greetingModel(t)
	s := enableTestAide(t, &m)
	for range 200 {
		s.history.add("audio", "Room audio", strings.Repeat("word ", 800), time.Now())
	}
	if s.history.size() > 32000 || len(s.history.Recent) > 80 || !s.history.dropped {
		t.Fatal("unbounded history")
	}
	before := len(s.history.Recent)
	m.historyCompacted(compactHistoryMsg{l: m.sh.live, s: s, err: fmt.Errorf("provider failure")})
	if len(s.history.Recent) != before || m.compactAideHistory() != nil {
		t.Fatal("failed compaction erased history or retried immediately")
	}
	m.stopAide()
	m.historyCompacted(compactHistoryMsg{l: m.sh.live, s: s, through: 1000, summary: "late result"})
	if s.history.Summary == "late result" {
		t.Fatal("disabled session accepted compaction")
	}
}

func TestFollowUpUsesRoomMemoryWithOnlyWebSearch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		input := body["input"].(string)
		for _, expected := range []string{"earlier summary", "We chose Kochi", "What is the weather there?"} {
			if !strings.Contains(input, expected) {
				t.Errorf("context omitted %q", expected)
			}
		}
		if strings.Contains(input, "test-key") || strings.Contains(input, "private-profile") {
			t.Error("system data leaked")
		}
		registered := body["tools"].([]any)
		if len(registered) != 1 || registered[0].(map[string]any)["type"] != "web_search" {
			t.Error("history granted more tools")
		}
		if body["store"] != false || body["previous_response_id"] != nil {
			t.Error("server-side history enabled")
		}
		json.NewEncoder(w).Encode(aideTestResponse("I can check the weather in Kochi.", false))
	}))
	defer server.Close()
	ai := &openAIGreeter{key: "test-key", responsesURL: server.URL}
	h := roomHistory{historySnapshot: historySnapshot{Summary: "earlier summary"}}
	h.add("audio", "Room audio", "We chose Kochi", time.Now())
	snapshot := h.snapshot()
	h.Recent[0].Text = "changed later"
	if _, err := ai.research(context.Background(), aideRequest{text: "What is the weather there?", history: snapshot}); err != nil {
		t.Fatal(err)
	}
}

func TestAideRecordsOnlyCompletedSpokenReplies(t *testing.T) {
	for _, completed := range []bool{true, false} {
		m, _ := greetingModel(t)
		m.client.sess.Username = "test_owner"
		s := enableTestAide(t, &m)
		s.history.add("audio", "Room audio", "We chose Kochi", time.Now())
		m.enqueueAide(RoomUser{Name: "Ada"}, "What is the weather there?", "local")
		m.nextGreeting()
		job := m.sh.live.greetings.job
		if job.request.ownerUsername != "test_owner" {
			t.Fatal("request did not use the signed-in owner's username")
		}
		if len(job.request.history.Recent) != 1 {
			t.Fatal("request did not snapshot room context")
		}
		job.text = "It may rain."
		m.audioEvent(AudioEvent{Type: "greeting-waiting", ID: job.id})
		if !strings.Contains(m.aideStatus(), "waiting for a gap") {
			t.Fatal("waiting state hidden")
		}
		m.audioEvent(AudioEvent{Type: "greeting-ended", ID: job.id, Completed: completed})
		n := 0
		for _, entry := range s.history.Recent {
			if entry.Kind == "reply" {
				n++
				if entry.Speaker != "AI voice for @test_owner" {
					t.Fatalf("reply attributed to %q", entry.Speaker)
				}
			}
		}
		if (n == 1) != completed {
			t.Fatal("unspoken reply was remembered, or spoken reply lost")
		}
	}
}

func TestTranscriptViewFitsAndClears(t *testing.T) {
	m, _ := greetingModel(t)
	s := enableTestAide(t, &m)
	s.captureOn = true
	s.history.add("audio", "Room audio", strings.Repeat("This is a long conversation. ", 30), time.Now())
	for _, size := range [][2]int{{80, 24}, {100, 32}, {80, 24}} {
		next, _ := m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m = next.(model)
		m.openAideMemory()
		lines := strings.Split(m.View().Content, "\n")
		if len(lines) > size[1] {
			t.Fatal("transcript view is taller than window")
		}
		for _, line := range lines {
			if lipgloss.Width(line) > size[0] {
				t.Fatal("transcript view is wider than window")
			}
		}
	}
	m.stopAide()
	if m.showInfo || strings.Contains(m.info.View(), "long conversation") {
		t.Fatal("transcript remains visible after disabling")
	}
}

func TestNamedAudioKeepsOriginalBesideEnglish(t *testing.T) {
	const original = "നമ്മൾ കൊച്ചി തിരഞ്ഞെടുത്തു."
	const english = "We chose Kochi."
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/audio":
			fmt.Fprintf(w, `{"text":%q}`, original)
		case "/translate":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				return
			}
			if body["input"] != original || body["tool_choice"] != "none" || body["store"] != false ||
				len(body["tools"].([]any)) != 0 {
				t.Error("translation should receive only the original speech and no tools")
			}
			json.NewEncoder(w).Encode(aideTestResponse(english, false))
		default:
			t.Error("unexpected request")
		}
	}))
	defer server.Close()
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	m.greeter.transcriptionURL = server.URL + "/audio"
	m.greeter.responsesURL = server.URL + "/translate"
	l.users = []RoomUser{{UserID: 42, Name: "Anu"}, {UserID: 81, Name: "Binu"}}
	m.openAideMemory()
	cmd := m.roomAudio(AudioEvent{Type: "transcript-audio", ID: s.id, UID: 42,
		Data: base64.StdEncoding.EncodeToString(greetingWAV([]byte{1, 2})), StartedMS: time.Now().UnixMilli()})
	l.users = l.users[1:]
	transcript := cmd().(transcriptMsg)
	translate := m.transcriptReceived(transcript)
	entry := s.history.Recent[0]
	if entry.Text != original || entry.Speaker != "Anu" {
		t.Fatalf("speaker or original lost: %+v", entry)
	}
	result := translate().(transcriptTranslationMsg)
	m.translationReceived(result)
	if entry := s.history.Recent[0]; entry.Text != original || entry.English != english || entry.Speaker != "Anu" {
		t.Fatalf("translation replaced original or label: %+v", entry)
	}
	if got := ansi.Strip(m.info.View()); !strings.Contains(got, english) || !strings.Contains(got, original) {
		t.Fatalf("expected both text versions: %s", got)
	}

	m.toggleTranscriptTranslation()
	m.translationReceived(result)
	if got := ansi.Strip(m.info.View()); strings.Contains(got, english) || !strings.Contains(got, original) {
		t.Fatalf("expected only the original after disabling translation: %s", got)
	}
	if got := m.transcriptSpeaker(l, 300); got != "Speaker 300" {
		t.Errorf("unresolved speaker = %q", got)
	}
}

func TestAideRecordsRoomSnapshotAndRoster(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	l.users = []RoomUser{
		{UserID: 1, Name: "Test Person", Username: "tester", IsSpeaker: true},
		{UserID: 2, Name: "Ada", Username: "ada", IsSpeaker: true},
		{UserID: 3, Name: "Bob", Username: "bob"},
	}
	m.toggleAide()
	s := l.aide.session
	defer s.cancel()
	first := s.history.Recent[0]
	if first.Kind != "event" || !strings.Contains(first.Text, "On stage: Test Person (@tester), Ada (@ada).") || !strings.Contains(first.Text, "In the audience: Bob (@bob).") {
		t.Fatalf("missing room snapshot: %+v", first)
	}
	after := []RoomUser{
		{UserID: 1, Name: "Test Person", Username: "tester", IsSpeaker: true},
		{UserID: 3, Name: "Bob", Username: "bob", IsSpeaker: true},
		{UserID: 4, Name: "Cy", Username: "cy"},
	}
	m.recordRoster(l.users, after)
	var got []string
	for _, e := range s.history.Recent[1:] {
		got = append(got, e.Text)
	}
	want := []string{"Cy (@cy) joined the room.", "Ada (@ada) left the room.", "Bob (@bob) went on stage."}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("roster events: %q", got)
	}
}

func TestAideChatAndAudioCarryHandles(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	s := enableTestAide(t, &m)
	m.aideChatReceived(aideChatMsg{l: l, session: s, messages: []roomMessage{
		{ID: "old", User: RoomUser{UserID: 9, Name: "Early", Username: "early"}, Text: "before Aide"},
	}})
	l.muted = true
	m.aideChatReceived(aideChatMsg{l: l, session: s, messages: []roomMessage{
		{ID: "ask", User: RoomUser{UserID: 5, Name: "Ada", Username: "ada"}, Text: "@tester tell a joke", Created: time.Now()},
	}})
	if len(s.history.Recent) != 2 || s.history.Recent[0].Speaker != "Early (@early)" || s.history.Recent[1].Speaker != "Ada (@ada)" || s.history.Recent[1].Text != "@tester tell a joke" {
		t.Fatalf("chat not fully recorded with handles: %+v", s.history.Recent)
	}
	if len(l.aide.queue) != 1 || userLabel(l.aide.queue[0].user) != "Ada (@ada)" {
		t.Fatalf("request lost its asker: %+v", l.aide.queue)
	}
	l.users = []RoomUser{{UserID: 5, Name: "Ada", Username: "ada"}}
	if m.transcriptSpeaker(l, 5) != "Ada (@ada)" || m.transcriptSpeaker(l, m.client.sess.UserID) != "Test Person (@tester)" {
		t.Fatal("audio speakers not labeled with handles")
	}
}

func TestMalayalamTranscriptionTrialPreservesSpeakerOrder(t *testing.T) {
	chunks := make(chan byte, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
			return
		}
		defer r.MultipartForm.RemoveAll()
		hint := r.FormValue("prompt")
		if languages := r.MultipartForm.Value["languages[]"]; len(r.MultipartForm.Value) != 3 ||
			strings.Join(languages, ",") != "ml,en" || r.FormValue("model") != "gpt-transcribe" ||
			!strings.Contains(hint, "മലയാളലിപിയിൽ") || !strings.Contains(hint, "Clubhouse username tester") ||
			strings.Contains(hint, "Aide") {
			t.Errorf("unexpected Malayalam profile fields: %v", r.MultipartForm.Value)
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		defer file.Close()
		data, err := io.ReadAll(file)
		if err != nil || len(data) < 46 {
			t.Errorf("could not read test audio: %v", err)
			return
		}
		chunks <- data[44]
		fmt.Fprint(w, `{"text":"ഇന്നത്തെ score എന്താണ്?"}`)
	}))
	defer server.Close()
	m, _ := greetingModel(t)
	s := enableTestAide(t, &m)
	m.greeter.transcriptionModel, m.greeter.transcriptionProfile = "gpt-transcribe", "ml-en"
	m.greeter.transcriptionURL = server.URL
	first := m.roomAudio(AudioEvent{Type: "transcript-audio", ID: s.id, UID: 7, StartedMS: time.Now().UnixMilli(),
		Data: base64.StdEncoding.EncodeToString(greetingWAV([]byte{1, 0}))})
	second := m.roomAudio(AudioEvent{Type: "transcript-audio", ID: s.id, UID: 7, StartedMS: time.Now().UnixMilli(),
		Data: base64.StdEncoding.EncodeToString(greetingWAV([]byte{2, 0}))})
	if first == nil || second != nil || len(s.audioQueue) != 1 {
		t.Fatal("the second chunk should wait for the same speaker's first chunk")
	}
	msg := first().(transcriptMsg)
	if msg.err != nil || msg.text != "ഇന്നത്തെ score എന്താണ്?" {
		t.Fatalf("unexpected transcript: %+v", msg)
	}
	// Consume the first result without scheduling translation for this test.
	m.toggleTranscriptTranslation()
	next := m.transcriptReceived(msg)
	if next == nil {
		t.Fatal("the second chunk did not dispatch")
	}
	msg = next().(transcriptMsg)
	if msg.err != nil || <-chunks != 1 || <-chunks != 2 {
		t.Fatal("the Malayalam profile changed within-speaker order")
	}
}

func TestTranscriptionProfileValidation(t *testing.T) {
	for _, tc := range []struct {
		model, profile string
		wantError      bool
	}{
		{"custom", "", false},
		{"gpt-transcribe", "ml-en", false},
		{"custom", "ml-en", true},
		{"gpt-transcribe", "unknown", true},
	} {
		ai := &openAIGreeter{transcriptionModel: tc.model, transcriptionProfile: tc.profile}
		if err := ai.validateTranscriptionProfile(); (err != nil) != tc.wantError {
			t.Errorf("model %q, profile %q: %v", tc.model, tc.profile, err)
		}
	}
}
