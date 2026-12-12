package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/net/websocket"
)

type greetingCommands struct{ bytes.Buffer }

func (*greetingCommands) Close() error { return nil }

func greetingModel(t *testing.T) (model, *greetingCommands) {
	t.Helper()
	m := fakeRoom(100, 32, true)
	m.greeter = &openAIGreeter{key: "test-key", model: "gpt-realtime-2.1", voice: "marin"}
	commands := &greetingCommands{}
	m.sh.live.stream = &Stream{stdin: commands, dir: t.TempDir()}
	return m, commands
}

func TestGreetingsNewListenersAndSpeakers(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	if l.greetings.enabled {
		t.Fatal("greetings must default to off")
	}
	m.toggleGreetings()
	if !l.greetings.enabled || len(l.greetings.queue) != 0 {
		t.Fatal("enabling should not welcome existing users")
	}
	users := append(append([]RoomUser{}, l.users...), RoomUser{UserID: 501, Name: "New Listener"}, RoomUser{UserID: 502, Name: "New Speaker", IsSpeaker: true})
	m.observeGreetings(users)
	m.observeGreetings(users)
	users[len(users)-2].IsSpeaker = true
	m.observeGreetings(users)
	if len(l.greetings.queue) != 2 || l.greetings.queue[0].UserID != 501 || l.greetings.queue[1].UserID != 502 {
		t.Fatalf("wrong queue: %+v", l.greetings.queue)
	}
	m.toggleGreetings()
	m.observeGreetings(append(users, RoomUser{UserID: 503}))
	if l.greetings.enabled || len(l.greetings.queue) != 0 {
		t.Fatal("disabled greeter queued someone")
	}
}

func TestGreetingKeyboardToggle(t *testing.T) {
	m, _ := greetingModel(t)
	next, _ := m.Update(tea.KeyPressMsg{Code: 'w', Text: "w"})
	m = next.(model)
	if !m.sh.live.greetings.enabled {
		t.Fatal("w did not enable greetings")
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: 'w', Text: "w"})
	m = next.(model)
	if m.sh.live.greetings.enabled {
		t.Fatal("w did not disable greetings")
	}
}

func TestGreetingToggleRequiresKeyAndStage(t *testing.T) {
	m, _ := greetingModel(t)
	m.greeter.key = ""
	m.toggleGreetings()
	if m.sh.live.greetings.enabled || !strings.Contains(m.err, "OPENAI_API_KEY") {
		t.Fatal("missing key accepted")
	}
	m.greeter.key = "test"
	m.sh.live.onStage = false
	m.toggleGreetings()
	if m.sh.live.greetings.enabled {
		t.Fatal("audience account enabled publishing")
	}
}

func TestGreetingCancellationDropsLateAudio(t *testing.T) {
	for _, reason := range []string{"disabled", "muted", "leaving", "new room", "disconnected", "demoted"} {
		t.Run(reason, func(t *testing.T) {
			m, commands := greetingModel(t)
			l := m.sh.live
			m.toggleGreetings()
			u := RoomUser{UserID: 501, Name: "Listener"}
			l.users = append(l.users, u)
			m.observeGreetings(l.users)
			if m.nextGreeting() == nil {
				t.Fatal("no greeting job")
			}
			job := l.greetings.job
			switch reason {
			case "disabled":
				m.toggleGreetings()
			case "muted":
				m.audioEvent(AudioEvent{Type: "muted", Muted: true})
			case "leaving":
				m.leave(false)
			case "new room":
				m.sh.live = &live{}
			case "disconnected":
				m.audioEvent(AudioEvent{Type: "state", State: "reconnecting"})
			case "demoted":
				l.users[0].IsSpeaker = false
				m.usersChanged(l.users)
				m.usersChanged(l.users)
			}
			m.greetingReady(greetingReadyMsg{l: l, job: job, audio: greetingWAV([]byte{0, 0}), text: "Hi!"})
			if strings.Contains(commands.String(), "greeting {") {
				t.Fatal("late result played")
			}
			job.cancel()
		})
	}
}

func TestGreetingQueueWaitsForPlaybackAndSkipsDeparted(t *testing.T) {
	m, commands := greetingModel(t)
	l := m.sh.live
	m.toggleGreetings()
	m.observeGreetings(append(l.users, RoomUser{UserID: 500, Name: "Gone"}))
	u := RoomUser{UserID: 501, Name: "Here"}
	l.users = append(l.users, u)
	m.observeGreetings(l.users)
	if m.nextGreeting() == nil || l.greetings.job.user.UserID != 501 {
		t.Fatal("departed user not skipped")
	}
	job := l.greetings.job
	defer job.cancel()
	if m.nextGreeting() != nil {
		t.Fatal("overlapping generation")
	}
	m.greetingReady(greetingReadyMsg{l: l, job: job, audio: greetingWAV([]byte{0, 0}), text: "Welcome, Here! Your AI greeter says hello."})
	if !job.playing || !strings.Contains(commands.String(), "greeting {") {
		t.Fatal("audio not sent to worker")
	}
	if m.nextGreeting() != nil {
		t.Fatal("overlapping playback")
	}
	m.audioEvent(AudioEvent{Type: "greeting-ended", ID: "obsolete"})
	if l.greetings.job != job {
		t.Fatal("old worker event affected current greeting")
	}
	m.audioEvent(AudioEvent{Type: "greeting-ended", ID: job.id})
	if l.greetings.job != nil {
		t.Fatal("playback not completed")
	}
}

func TestGreetingMuteStopsPlaybackAndPausesQueue(t *testing.T) {
	m, commands := greetingModel(t)
	l := m.sh.live
	m.toggleGreetings()
	l.users = append(l.users, RoomUser{UserID: 501, Name: "A"}, RoomUser{UserID: 502, Name: "B"})
	m.observeGreetings(l.users)
	m.nextGreeting()
	job := l.greetings.job
	m.greetingReady(greetingReadyMsg{l: l, job: job, audio: greetingWAV([]byte{0, 0}), text: "Welcome!"})
	m.audioEvent(AudioEvent{Type: "muted", Muted: true})
	if !strings.Contains(commands.String(), "greeting-stop\n") || len(l.greetings.queue) != 1 || m.nextGreeting() != nil {
		t.Fatal("mute did not stop and pause greetings")
	}
	l.greetings.notBefore = time.Time{}
	m.audioEvent(AudioEvent{Type: "muted", Muted: false})
	if l.greetings.job == nil || l.greetings.job.user.UserID != 502 {
		t.Fatal("unmute did not resume queue")
	}
	l.greetings.job.cancel()
}

func TestCreatorNameLookupUsesCreatorOnly(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]int64
		json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path != "/get_profile" || r.Method != "POST" || body["user_id"] != 77 {
			t.Error("wrong creator request")
		}
		fmt.Fprint(w, `{"success":true,"user_profile":{"name":"Sam","bio":"do-not-use","clubs":[{"name":"ignored"}]}}`)
	}))
	defer server.Close()
	name, err := newClient(server.URL).creatorName(context.Background(), 77)
	if err != nil || name != "Sam" {
		t.Fatalf("name=%q err=%v", name, err)
	}
	p := greetingProfile{Name: "Ada", Creator: name, Room: "Late Night Jazz"}
	if p.roomPhrase() != "Sam's room, Late Night Jazz" {
		t.Fatal(p.roomPhrase())
	}
}

func TestRoomCreatorIsNotJustAnyModerator(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	l.room.CreatorID = 12
	id, name := m.roomCreator()
	if id != 12 || name != "Grace Hopper" {
		t.Fatalf("wrong creator: %d %q", id, name)
	}
	l.room.Created = true
	id, name = m.roomCreator()
	if id != m.client.sess.UserID || name != m.client.sess.Name {
		t.Fatal("created room did not use own name")
	}
	l.room.Created = false
	l.room.CreatorID = 900
	id, name = m.roomCreator()
	if id != 900 || name != "" {
		t.Fatal("invented creator from a moderator")
	}
}

func TestCreatorNameFailureIsNotInvented(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "unavailable", 503) }))
	defer server.Close()
	if _, err := newClient(server.URL).creatorName(context.Background(), 77); err == nil {
		t.Fatal("lookup should fail")
	}
	if _, err := newClient(server.URL).creatorName(context.Background(), 0); err == nil {
		t.Fatal("missing creator should fail")
	}
}

func realtimeTestServer(t *testing.T, events []map[string]any, instructions ...string) *httptest.Server {
	t.Helper()
	expectedInstructions := greetingInstructions
	if len(instructions) > 0 {
		expectedInstructions = instructions[0]
	}
	return realtimeTestServerChecked(t, events, expectedInstructions, nil)
}

func realtimeTestServerChecked(t *testing.T, events []map[string]any, expectedInstructions string, inspect func(string)) *httptest.Server {
	t.Helper()
	return realtimeTestServerWithVoice(t, "marin", expectedInstructions, inspect, func() []map[string]any { return events })
}

func realtimeTestServerWithVoice(t *testing.T, voice, expectedInstructions string, inspect func(string), events func() []map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(websocket.Handler(func(ws *websocket.Conn) {
		defer ws.Close()
		if ws.Request().Header.Get("Authorization") != "Bearer test-key" {
			t.Error("wrong OpenAI auth")
		}
		websocket.JSON.Send(ws, map[string]any{"type": "session.created"})
		var update struct {
			Type    string
			Session struct {
				Instructions string
				Tools        []json.RawMessage
				ToolChoice   string `json:"tool_choice"`
				Audio        struct {
					Output struct {
						Voice  string
						Format struct {
							Type string
							Rate int
						}
					}
				}
			}
		}
		if err := websocket.JSON.Receive(ws, &update); err != nil {
			return
		}
		if update.Type != "session.update" || update.Session.Instructions != expectedInstructions || update.Session.Audio.Output.Format.Rate != 24000 || update.Session.Audio.Output.Voice != voice {
			t.Error("wrong session configuration")
		}
		if update.Session.Tools == nil || len(update.Session.Tools) != 0 || update.Session.ToolChoice != "none" {
			t.Error("voice model must explicitly have no tools")
		}
		websocket.JSON.Send(ws, map[string]any{"type": "session.updated"})
		var request struct {
			Type     string
			Response struct {
				Input []struct{ Content []struct{ Text string } }
			}
		}
		if err := websocket.JSON.Receive(ws, &request); err != nil {
			return
		}
		if request.Type != "response.create" || len(request.Response.Input) != 1 || !strings.Contains(request.Response.Input[0].Content[0].Text, "Ada") {
			t.Error("missing newcomer context")
		}
		if inspect != nil {
			inspect(request.Response.Input[0].Content[0].Text)
		}
		for _, event := range events() {
			if websocket.JSON.Send(ws, event) != nil {
				return
			}
		}
	}))
}

func TestOpenAIGreetingAudioAndFailures(t *testing.T) {
	pcm := []byte{0, 1, 2, 3}
	for _, tc := range []struct {
		name, status, audio, transcript string
		wantErr                         bool
	}{
		{"complete", "completed", base64.StdEncoding.EncodeToString(pcm), "Hey Ada! Welcome to Sam's room, Late Night Jazz. Glad you're here!", false},
		{"varied", "completed", base64.StdEncoding.EncodeToString(pcm), "Ada, nice to have you in Sam's room, Late Night Jazz. Enjoy!", false},
		{"missing room", "completed", base64.StdEncoding.EncodeToString(pcm), "Hi Ada, welcome to Sam's room. Have fun.", true},
		{"wrong creator", "completed", base64.StdEncoding.EncodeToString(pcm), "Hi Ada, welcome to Bob's room, Late Night Jazz.", true},
		{"incomplete", "incomplete", base64.StdEncoding.EncodeToString(pcm), "Hello Ada", true},
		{"empty", "completed", "", "Hello Ada", true},
		{"invalid base64", "completed", "bad~", "Hello Ada", true},
		{"too long", "completed", base64.StdEncoding.EncodeToString(pcm), strings.Repeat("word ", 36), true},
		{"too much audio", "completed", base64.StdEncoding.EncodeToString(make([]byte, 24000*2*16)), "Hello Ada", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := realtimeTestServer(t, []map[string]any{
				{"type": "response.output_audio.delta", "delta": tc.audio},
				{"type": "response.output_audio_transcript.delta", "delta": tc.transcript},
				{"type": "response.done", "response": map[string]string{"status": tc.status}},
			})
			defer server.Close()
			g := &openAIGreeter{key: "test-key", endpoint: "ws" + strings.TrimPrefix(server.URL, "http"), model: "test", voice: "marin"}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			wav, text, err := g.greet(ctx, greetingProfile{Name: "Ada", Creator: "Sam", Room: "Late Night Jazz"})
			if (err != nil) != tc.wantErr {
				t.Fatalf("unexpected result: %v", err)
			}
			if tc.wantErr {
				return
			}
			if text != tc.transcript || string(wav[:4]) != "RIFF" || binary.LittleEndian.Uint32(wav[24:]) != 24000 || !bytes.Equal(wav[44:], pcm) {
				t.Fatal("incorrect WAV or transcript")
			}
		})
	}
}

func TestOpenAIGreetingCancellation(t *testing.T) {
	connected := make(chan struct{})
	server := httptest.NewServer(websocket.Handler(func(ws *websocket.Conn) {
		defer ws.Close()
		close(connected)
		var v any
		websocket.JSON.Receive(ws, &v) // caller cancels before a session event
	}))
	defer server.Close()
	g := &openAIGreeter{key: "test-key", endpoint: "ws" + strings.TrimPrefix(server.URL, "http"), model: "test"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { _, _, err := g.greet(ctx, greetingProfile{Name: "Ada"}); result <- err }()
	select {
	case <-connected:
	case <-time.After(3 * time.Second):
		t.Fatal("did not connect")
	}
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("canceled request succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("cancel did not close websocket")
	}
}

func TestGreetingTemporaryAudioIsPrivateAndEscaped(t *testing.T) {
	m, commands := greetingModel(t)
	s := m.sh.live.stream
	if err := s.PlayGreeting(greetingPlayback{ID: "123"}, greetingWAV([]byte{0, 0})); err != nil {
		t.Fatal(err)
	}
	var command struct{ ID, File string }
	if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(commands.String(), "greeting "))), &command); err != nil {
		t.Fatal(err)
	}
	stat, err := os.Stat(command.File)
	if err != nil {
		t.Fatal(err)
	}
	if stat.Mode().Perm() != 0600 || filepath.Dir(command.File) != s.dir || command.ID != "123" {
		t.Fatal("unsafe temporary file")
	}
}

func TestRosterRequestsAreSerializedAndRecoverAfterError(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	if m.loadUsers() == nil || m.loadUsers() != nil {
		t.Fatal("overlapping roster requests")
	}
	updated, _ := m.Update(usersMsg{l: l, err: fmt.Errorf("failed")})
	m = updated.(model)
	if l.usersLoading || m.loadUsers() == nil {
		t.Fatal("failed request blocked polling")
	}
}
