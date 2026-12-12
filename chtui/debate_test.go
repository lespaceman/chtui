package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDebateGIFLoop(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Channel string
			GIFID   string `json:"giphy_id"`
			UserID  int64  `json:"user_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.URL.Path != "/gif_reaction" ||
			body.Channel != "room" || body.GIFID != "avatar1" || body.UserID != 123 {
			t.Errorf("unexpected GIF request %s: %+v (%v)", r.URL.Path, body, err)
		}
		fmt.Fprint(w, `{"display_time_s":7}`)
		if calls.Add(1) == 2 {
			cancel()
		}
	}))
	agent := debateAgent{gifID: "avatar1", client: newClient(server.URL)}
	agent.client.sess = &Session{UserID: 123}
	agent.loopGif(ctx, "room", func(err error) { t.Errorf("GIF loop failed: %v", err) })
	server.Close()
	if calls.Load() != 2 || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("got %d GIF requests, context = %v", calls.Load(), ctx.Err())
	}
}

func TestDebateRoom(t *testing.T) {
	for _, mode := range []string{"complete", "Trump versus Sanders", "Agnostic versus Atheist", "stage invitations", "hand raise upgrade required", "second account denied stage", "interrupted"} {
		t.Run(mode, func(t *testing.T) {
			waitForInvite := mode == "stage invitations" || mode == "hand raise upgrade required"
			var mu sync.Mutex
			calls := map[string][]string{}
			var hands atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				uid := r.Header.Get("CH-UserID")
				var body struct {
					Channel string
					Raise   bool `json:"raise_hands"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Channel != "debate-room" {
					t.Errorf("room request %s: body=%+v, err=%v", r.URL.Path, body, err)
				}
				mu.Lock()
				calls[uid] = append(calls[uid], r.URL.Path)
				mu.Unlock()
				switch r.URL.Path {
				case "/join_channel":
					fmt.Fprint(w, `{"token":"listener-token"}`)
				case "/audience_reply":
					if !waitForInvite || !body.Raise {
						t.Errorf("unexpected hand raise by %s", uid)
					}
					hands.Add(1)
					if mode == "hand raise upgrade required" {
						http.Error(w, `{"error_message":"We're rolling out new room changes! Please upgrade your app on the App Store or Google Play."}`, http.StatusBadRequest)
						return
					}
					fmt.Fprint(w, `{"success":true}`)
				case "/get_channel":
					if hands.Load() != 2 {
						fmt.Fprint(w, `{"channel":"debate-room"}`)
						return
					}
					fmt.Fprint(w, `{"channel":"debate-room","users":[{"user_id":1,"is_invited_as_speaker":true},{"user_id":2,"is_invited_as_speaker":true}]}`)
				case "/become_speaker":
					if waitForInvite && hands.Load() != 2 {
						t.Errorf("user %s tried to take the stage before both agents raised hands", uid)
					}
					if uid == "2" && mode == "second account denied stage" {
						http.Error(w, `{"error_message":"closed stage"}`, http.StatusForbidden)
						return
					}
					fmt.Fprint(w, `{"token":"speaker-token"}`)
				case "/leave_channel":
					fmt.Fprint(w, `{"success":true}`)
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			agents := [2]*debateAgent{
				{account: "first", persona: "optimist", client: newClient(server.URL)},
				{account: "second", persona: "pragmatist", client: newClient(server.URL)},
			}
			voices := [2]string{"marin", "cedar"}
			sides := [2]string{"supporting", "opposing"}
			secondLabel := "pragmatist"
			rounds := 2
			switch mode {
			case "Trump versus Sanders":
				agents[0].persona, agents[1].persona = "trump", "sanders"
				voices = [2]string{"cedar", "echo"}
				sides = [2]string{"Donald Trump", "Bernie Sanders"}
				secondLabel = "Bernie Sanders"
			case "Agnostic versus Atheist":
				agents[0].persona, agents[1].persona = "agnostic", "atheist"
				voices = [2]string{"cedar", "echo"}
				sides = [2]string{"Agnostic", "Atheist"}
				secondLabel = "Atheist"
				rounds = 18
			}
			for i, agent := range agents {
				agent.client.sess = &Session{UserID: int64(i + 1), Token: "saved-login"}
			}
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			var out, recording bytes.Buffer
			var turn int
			speak := func(_ context.Context, voice, instructions string, input any) ([]byte, string, error) {
				i := turn % 2
				preset := debatePersonas[agents[i].persona]
				if voice != voices[i] || !strings.Contains(instructions, preset.instructions) {
					t.Errorf("turn %d used voice %s and instructions %q", turn, voice, instructions)
				}
				if mode == "Trump versus Sanders" && (strings.Contains(instructions, "a yes-or-no question") ||
					(turn < 2 && !strings.Contains(instructions, "an AI simulation of "+sides[i]))) {
					t.Errorf("named persona turn %d got instructions %q", turn, instructions)
				}
				if mode == "Agnostic versus Atheist" && (strings.Contains(instructions, "a yes-or-no question") ||
					(turn == 2 && !strings.Contains(instructions, "burden of proof")) ||
					(turn == 32 && !strings.Contains(instructions, "nonintervening creator"))) {
					t.Errorf("philosophy turn %d got instructions %q", turn, instructions)
				}
				raw, _ := json.Marshal(input)
				var prompt struct {
					Topic string       `json:"topic"`
					Round int          `json:"round"`
					Turns []debateTurn `json:"previous_turns"`
				}
				if err := json.Unmarshal(raw, &prompt); err != nil || prompt.Topic != "Debate this?" ||
					prompt.Round != turn/2+1 || len(prompt.Turns) != turn {
					t.Errorf("turn %d got context %s (%v)", turn, raw, err)
				}
				if turn > 0 && len(prompt.Turns) == turn {
					prior := prompt.Turns[turn-1]
					if prior.Side != sides[(turn-1)%2] || prior.Text != fmt.Sprintf("Argument %d.", turn) {
						t.Errorf("unexpected prior turn %+v", prior)
					}
				}
				turn++
				if mode == "interrupted" && turn == 2 {
					stop()
				}
				return greetingWAV([]byte{byte(turn), 0}), fmt.Sprintf("Argument %d.", turn), nil
			}
			err := runDebate(ctx, agents, Audio{fake: true}, "debate-room", "Debate this?", rounds, waitForInvite, speak, &recording, &out, io.Discard)
			switch mode {
			case "complete", "Trump versus Sanders", "Agnostic versus Atheist", "stage invitations", "hand raise upgrade required":
				if err != nil || turn != rounds*2 || !strings.Contains(out.String(), fmt.Sprintf("second (%s): Argument %d.", secondLabel, turn)) {
					t.Fatalf("got %d turns, error %v, output %q", turn, err, &out)
				}
				if pcm := recording.Bytes(); len(pcm) != turn*2+(turn-1)*19200 ||
					pcm[0] != 1 || pcm[(turn-1)*19202] != byte(turn) {
					t.Fatalf("unexpected recording length or turn order (%d bytes)", len(pcm))
				}
				if mode == "Agnostic versus Atheist" {
					for _, phase := range []string{"Opening positions", "Arguments and rebuttals", "Cross-examination", "Tests and revisions", "Closing statements"} {
						if !strings.Contains(out.String(), phase) {
							t.Errorf("long debate missed %s", phase)
						}
					}
				}
				if mode == "hand raise upgrade required" && strings.Count(out.String(), "Ask a moderator to invite") != 2 {
					t.Fatalf("expected a direct invitation request for both accounts, got %q", out.String())
				}
			case "second account denied stage":
				if err == nil || !strings.Contains(err.Error(), "closed stage") || turn != 0 || recording.Len() != 0 {
					t.Fatalf("got %d turns and error %v", turn, err)
				}
			case "interrupted":
				if !errors.Is(err, context.Canceled) || turn != 2 || strings.Contains(out.String(), "Argument 2.") ||
					!bytes.Equal(recording.Bytes(), []byte{1, 0}) {
					t.Fatalf("got %d turns, error %v, output %q", turn, err, &out)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			for _, uid := range []string{"1", "2"} {
				want := []string{"/join_channel", "/become_speaker", "/leave_channel"}
				if waitForInvite {
					// A poll can happen before both requests have reached the mock server.
					got := calls[uid]
					if len(got) < 5 || !reflect.DeepEqual(got[:2], []string{"/join_channel", "/audience_reply"}) ||
						!reflect.DeepEqual(got[len(got)-2:], []string{"/become_speaker", "/leave_channel"}) {
						t.Errorf("user %s did not join, ask for the stage, and leave in order: %v", uid, got)
						continue
					}
					for _, path := range got[2 : len(got)-2] {
						if path != "/get_channel" {
							t.Errorf("unexpected request before invitation: %s", path)
						}
					}
					continue
				}
				if !reflect.DeepEqual(calls[uid], want) {
					t.Errorf("user %s called %v, want %v", uid, calls[uid], want)
				}
			}
		})
	}
}

func TestDebateHistoryKeepsOpeningsAndRecentTurns(t *testing.T) {
	history := make([]debateTurn, 8)
	for i := range history {
		history[i] = debateTurn{Round: i/2 + 1, Text: strings.Repeat("a", 3500)}
	}
	context := debateHistory(history)
	want := append([]debateTurn{}, history[:2]...)
	want = append(want, history[5:]...)
	if !reflect.DeepEqual(context, want) {
		t.Fatalf("got %d turns, want both openings and the latest three turns", len(context))
	}
}

func TestSaveDebateRecording(t *testing.T) {
	for _, pcm := range [][]byte{nil, {1, 0, 2, 0}} {
		path := filepath.Join(t.TempDir(), "debate.wav")
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := saveDebateRecording(file, bytes.NewBuffer(pcm)); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if len(pcm) == 0 {
			if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("empty recording should be removed, got %v", err)
			}
		} else if err != nil || !bytes.Equal(data, greetingWAV(pcm)) {
			t.Fatalf("could not read the saved WAV: %v", err)
		}
	}
}
