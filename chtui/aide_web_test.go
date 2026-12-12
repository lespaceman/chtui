package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func aideTestResponse(text string, search bool) map[string]any {
	var output []any
	annotations := []any{}
	if search {
		output = append(output, map[string]any{"type": "web_search_call", "status": "completed", "action": map[string]string{"type": "search"}})
		annotations = append(annotations, map[string]string{"type": "url_citation", "title": "NASA", "url": "https://www.nasa.gov/news/"})
	}
	output = append(output, map[string]any{"type": "message", "role": "assistant", "status": "completed", "content": []any{
		map[string]any{"type": "output_text", "text": text, "annotations": annotations},
	}})
	return map[string]any{"status": "completed", "output": output}
}

func TestAideSearchOnlyAndNoSystemContext(t *testing.T) {
	t.Setenv("AIDE_PRIVATE_SENTINEL", "private-environment-value")
	const prompt = "Search NASA for launch news"
	const answer = "Ada, NASA has the latest launch news."
	var calls atomic.Int32
	responses := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("wrong API method or auth")
		}
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		if json.Unmarshal(body, &req) != nil {
			t.Error("invalid JSON")
		}
		var input map[string]any
		json.Unmarshal([]byte(req["input"].(string)), &input)
		if len(input) != 4 || input["current_request"] != prompt || input["asked_by"] != "Ada Sender" || input["account_owner"] != "Robin (@test_owner)" || input["mode"] != "chat" {
			t.Errorf("model must get the request and distinct owner and speaker labels: %v", req["input"])
		}
		if req["store"] != false || req["tool_choice"] != "auto" || req["max_tool_calls"] != float64(3) {
			t.Error("request is not isolated, stateless, and bounded")
		}
		instructions := req["instructions"].(string)
		if instructions != aideInstructions+aideVoiceInstructions || strings.Contains(instructions, "test_owner") ||
			strings.Contains(instructions, "Aide") || !strings.Contains(instructions, "use its public @username when available") {
			t.Error("instructions must be independent of the account label")
		}
		for _, forbidden := range []string{"metadata", "previous_response_id", "conversation", "user", "user_location", "include", "background"} {
			if _, ok := req[forbidden]; ok {
				t.Errorf("unnecessary context field %s", forbidden)
			}
		}
		registered := req["tools"].([]any)
		if len(registered) != 1 || registered[0].(map[string]any)["type"] != "web_search" {
			t.Error("agent must only receive hosted web_search")
		}
		if len(registered[0].(map[string]any)) != 2 {
			t.Error("unexpected search configuration, such as location or credentials")
		}
		for _, secret := range []string{"test-key", "private-environment-value", "private-profile", "1234567"} {
			if strings.Contains(string(body), secret) {
				t.Errorf("private data included in model context: %s", secret)
			}
		}
		json.NewEncoder(w).Encode(aideTestResponse(answer+" citeturn0search0", true))
	}))
	defer responses.Close()
	voice := realtimeTestServerChecked(t, []map[string]any{
		{"type": "response.output_audio.delta", "delta": base64.StdEncoding.EncodeToString([]byte{0, 1})},
		{"type": "response.output_audio_transcript.delta", "delta": answer},
		{"type": "response.done", "response": map[string]string{"status": "completed"}},
	}, aideSpeechInstructions, func(input string) {
		var fields map[string]string
		if json.Unmarshal([]byte(input), &fields) != nil || len(fields) != 1 || fields["text"] != answer {
			t.Errorf("voice received more than the completed answer: %s", input)
		}
	})
	defer voice.Close()
	ai := &openAIGreeter{key: "test-key", responsesURL: responses.URL, endpoint: "ws" + strings.TrimPrefix(voice.URL, "http"), model: "test", voice: "marin"}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	audio, reply, err := ai.answer(ctx, aideRequest{
		user: RoomUser{UserID: 1234567, Name: "Ada Sender", Raw: json.RawMessage(`{"bio":"private-profile"}`)},
		text: prompt, ownerName: "Robin", ownerUsername: "test_owner",
	})
	if err != nil || reply.Text != answer || len(reply.Sources) != 1 || len(audio) != 46 || calls.Load() != 1 {
		t.Fatalf("bad search-to-voice result: %+v, %v", reply, err)
	}
}

func TestAideRejectsOtherToolsAndBadAnswers(t *testing.T) {
	for _, tool := range []string{"function_call", "mcp_call", "computer_call", "file_search_call", "code_interpreter_call", "shell_call", "apply_patch_call", "custom_tool_call"} {
		t.Run(tool, func(t *testing.T) {
			data := fmt.Sprintf(`{"status":"completed","output":[{"type":%q,"name":"read_file","arguments":"/private/local"}]}`, tool)
			if _, err := parseAideReply([]byte(data)); err == nil {
				t.Fatal("unsupported tool was accepted")
			}
		})
	}
	for _, body := range []string{
		`not json`,
		`{"status":"incomplete","output":[]}`,
		`{"status":"completed","output":[]}`,
		`{"status":"completed","output":[{"type":"web_search_call","status":"failed"}]}`,
	} {
		if _, err := parseAideReply([]byte(body)); err == nil {
			t.Fatalf("invalid answer accepted: %s", body)
		}
	}
	for _, text := range []string{"", strings.Repeat("x", 4001)} {
		data, _ := json.Marshal(aideTestResponse(text, false))
		if _, err := parseAideReply(data); err == nil {
			t.Fatal("empty or oversized speech accepted")
		}
	}
	// An answer over the word limit is cut at a sentence, not dropped.
	long, _ := json.Marshal(aideTestResponse("Short one. "+strings.Repeat("word ", 77)+"end. Never spoken.", false))
	if reply, err := parseAideReply(long); err != nil || reply.Text != "Short one. "+strings.Repeat("word ", 77)+"end." {
		t.Fatalf("long answer not trimmed to a sentence: %q %v", reply.Text, err)
	}
	if got := fitSpeech("It works. The catch? "+strings.Repeat("word ", 90), 80); got != "It works." {
		t.Fatalf("trimmed answer ends on a dangling question: %q", got)
	}
	if got := fitSpeech(strings.Repeat("word ", 90), 80); len(strings.Fields(got)) != 80 {
		t.Fatalf("unbroken answer not cut at the limit: %d words", len(strings.Fields(got)))
	}
	data, _ := json.Marshal(aideTestResponse("A searched answer.", true))
	data = []byte(strings.ReplaceAll(string(data), "https://www.nasa.gov/news/", "file:///private/secret"))
	if _, err := parseAideReply(data); err == nil {
		t.Fatal("searched answer without a usable citation accepted")
	}
}

func TestAideSpeaksFinalAnswerOnly(t *testing.T) {
	response := aideTestResponse("Ada, here's the answer.", true)
	response["output"] = append([]any{
		map[string]any{"type": "reasoning", "summary": []any{map[string]string{"text": "private reasoning"}}},
		map[string]any{"type": "message", "role": "assistant", "status": "completed", "phase": "commentary", "content": []any{map[string]string{"type": "output_text", "text": "Searching now..."}}},
	}, response["output"].([]any)...)
	data, _ := json.Marshal(response)
	reply, err := parseAideReply(data)
	if err != nil || reply.Text != "Ada, here's the answer." {
		t.Fatalf("progress or reasoning entered the spoken answer: %+v %v", reply, err)
	}
}

func TestAideSourcesSurvivePlaybackWithoutChangingQueuedRequests(t *testing.T) {
	m, _ := greetingModel(t)
	l := m.sh.live
	enableTestAide(t, &m)
	m.enqueueAide(RoomUser{UserID: 501, Name: "Ada"}, "search NASA news", "local")
	m.nextGreeting()
	job := l.greetings.job
	defer job.cancel()
	reply := &aideReply{Text: "Ada, NASA shares the latest launch news.", Sources: []aideSource{{Title: "NASA news", URL: "https://www.nasa.gov/news/"}}}
	m.greetingReady(greetingReadyMsg{l: l, job: job, audio: greetingWAV([]byte{0, 1}), text: reply.Text, reply: reply})
	m.audioEvent(AudioEvent{Type: "greeting-started", ID: job.id})
	m.audioEvent(AudioEvent{Type: "greeting-ended", ID: job.id})
	if l.aide.lastReply != reply || !strings.Contains(ansi.Strip(m.statusBar()), "b reply/sources") {
		t.Fatal("sources were lost after playback")
	}
	m.enqueueAide(RoomUser{UserID: 502, Name: "Bob"}, "tell a joke", "local")
	if len(l.aide.queue) != 1 || l.aide.queue[0].text != "tell a joke" {
		t.Fatal("previous reply became request context")
	}
	m.stopAide()
}

func TestAideSearchErrorsArePrivateAndRedirectsAreBlocked(t *testing.T) {
	var redirected atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1) }))
	defer destination.Close()
	for _, status := range []int{401, 429, 500, 307} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", destination.URL)
				w.WriteHeader(status)
				fmt.Fprint(w, "private-provider-detail: Bearer test-key")
			}))
			defer server.Close()
			ai := &openAIGreeter{key: "test-key", responsesURL: server.URL}
			_, err := ai.research(context.Background(), aideRequest{text: "test"})
			if err == nil || strings.Contains(err.Error(), "test-key") || strings.Contains(err.Error(), "private-provider-detail") {
				t.Fatalf("unsafe error: %v", err)
			}
		})
	}
	if redirected.Load() != 0 {
		t.Fatal("followed a redirect with private request data")
	}
}

func TestAideCancelStopsSearch(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
		close(stopped)
	}))
	defer server.Close()
	ai := &openAIGreeter{key: "test-key", responsesURL: server.URL}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { _, _, err := ai.answer(ctx, aideRequest{text: "search news"}); result <- err }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("search did not start")
	}
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("canceled search succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("search cancellation blocked")
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("HTTP request was not canceled")
	}
}

func TestAideSourceLinksAndView(t *testing.T) {
	for _, raw := range []string{"file:///tmp/secret", "https://localhost/x", "http://127.0.0.1/", "http://192.168.1.2/", "http://169.254.169.254/", "http://host.local/", "https://user:pass@example.com/", "https://example.com/\x1b]52;x", "javascript:alert(1)"} {
		if publicSourceURL(raw) {
			t.Errorf("unsafe citation accepted: %q", raw)
		}
	}
	reply := &aideReply{Text: "Ada, NASA shares the latest launch news.", Sources: []aideSource{{Title: "NASA news", URL: "https://www.nasa.gov/news/"}}}
	for _, screen := range []screen{scrLive, scrRooms, scrFriends} {
		m := fakeRoom(80, 24, true)
		m.screen, m.sh.live.aide.lastReply = screen, reply
		next, _ := m.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
		m = next.(model)
		if !m.showInfo || !strings.Contains(ansi.Strip(m.info.View()), "NASA news") || !strings.Contains(m.info.View(), "\x1b]8;") {
			t.Fatal("source view is missing clickable citations")
		}
		for _, size := range [][2]int{{80, 24}, {100, 32}, {80, 24}} {
			next, _ = m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			m = next.(model)
			lines := strings.Split(m.View().Content, "\n")
			if len(lines) > size[1] {
				t.Fatal("source view is taller than window")
			}
			for _, line := range lines {
				if lipgloss.Width(line) > size[0] {
					t.Fatal("source view is wider than window")
				}
			}
		}
	}
}

func TestGreetingJobSendsOnlyNamesAndRoomTitle(t *testing.T) {
	const greeting = "Hey Ada! Welcome to Test Person's room, Late Night Jazz. Enjoy!"
	voice := realtimeTestServerChecked(t, []map[string]any{
		{"type": "response.output_audio.delta", "delta": base64.StdEncoding.EncodeToString([]byte{0, 1})},
		{"type": "response.output_audio_transcript.delta", "delta": greeting},
		{"type": "response.done", "response": map[string]string{"status": "completed"}},
	}, greetingInstructions, func(input string) {
		var p map[string]string
		if json.Unmarshal([]byte(input), &p) != nil || len(p) != 3 || p["room"] != "Late Night Jazz" || p["name"] != "Ada" || p["creator"] != "Test Person" {
			t.Errorf("wrong welcome context: %s", input)
		}
	})
	defer voice.Close()
	m, _ := greetingModel(t)
	m.greeter.endpoint = "ws" + strings.TrimPrefix(voice.URL, "http")
	m.sh.live.room.Created, m.sh.live.room.Topic = true, "Late Night Jazz"
	m.toggleGreetings()
	m.sh.live.users = append(m.sh.live.users, RoomUser{UserID: 501, Name: "Ada", Raw: json.RawMessage(`{"bio":"secret-bio"}`)})
	m.observeGreetings(m.sh.live.users)
	cmd := m.nextGreeting()
	if cmd == nil {
		t.Fatal("no greeting scheduled")
	}
	msg := cmd().(greetingReadyMsg)
	if msg.err != nil || msg.text != greeting {
		t.Fatalf("greeting failed: %v", msg.err)
	}
}

func TestAideVoiceOverrideAppliesToPrewarmAndRetry(t *testing.T) {
	const answer = "Ada, ഇന്ന് score രണ്ട് ആണ്."
	responses := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(aideTestResponse(answer, false))
	}))
	defer responses.Close()
	var attempts atomic.Int32
	speech := realtimeTestServerWithVoice(t, "cedar", aideSpeechInstructions, func(input string) {
		var request map[string]string
		if json.Unmarshal([]byte(input), &request) != nil || request["text"] != answer {
			t.Errorf("synthesis received a different answer: %s", input)
		}
	}, func() []map[string]any {
		transcript := answer
		if attempts.Add(1) == 1 {
			transcript = "Ada, ഇന്ന് score മൂന്ന് ആണ്."
		}
		return []map[string]any{
			{"type": "response.output_audio.delta", "delta": "AAE="},
			{"type": "response.output_audio_transcript.delta", "delta": transcript},
			{"type": "response.done", "response": map[string]string{"status": "completed"}},
		}
	})
	defer speech.Close()
	g := &openAIGreeter{key: "test-key", responsesURL: responses.URL, voice: "marin", aideVoice: "cedar",
		endpoint: "ws" + strings.TrimPrefix(speech.URL, "http"), model: "test"}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	wav, reply, err := g.answer(ctx, aideRequest{text: "score?", via: "voice"})
	if err != nil || len(wav) != 46 || attempts.Load() != 2 || reply.voiceRetry != "readback_mismatch" || g.voice != "marin" {
		t.Fatalf("unexpected trial result: audio bytes=%d, attempts=%d, reply=%+v, err=%v", len(wav), attempts.Load(), reply, err)
	}
}
