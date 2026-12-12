package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAmbiguousVoiceAddressIsCheckedBeforeQueueing(t *testing.T) {
	for _, tc := range []struct {
		name, turn, response, invalidate string
		wantReply                        bool
	}{
		{"third person", "Meera, what did tester say?", `{"decision":"other"}`, "", false},
		{"first name mention", "Meera, what did Milo say?", `{"decision":"other"}`, "", false},
		{"shared first name", "Milo, how was your trip?", `{"decision":"other"}`, "", false},
		{"last name address", "ഇന്നത്തെ സ്കോർ എന്താണ്, Emm?", `{"decision":"addressed"}`, "", true},
		{"greeting to the room", "Hey, tester said to ask Meera.", `{"decision":"other"}`, "", false},
		{"quoted call", "“Hey tester, tell a joke”", `{"decision":"other"}`, "", false},
		{"Malayalam suffix", "ഇന്നത്തെ സ്കോർ എന്താണ്, tester?", `{"decision":"addressed"}`, "", true},
		{"unclear", "Tester said what?", `{"decision":"unclear"}`, "", false},
		{"malformed", "What do you think, tester?", `{"decision":"addressed","extra":"text"}`, "", false},
		{"duplicate decision", "What do you think, tester?", `{"decision":"other","decision":"addressed"}`, "", false},
		{"markdown", "What do you think, tester?", `{"decision":"[addressed](https://example.com)"}`, "", false},
		{"stop wins", "What do you think, tester?", `{"decision":"addressed"}`, "stop", false},
		{"mute wins", "What do you think, tester?", `{"decision":"addressed"}`, "mute", false},
		{"renewed speech wins", "What do you think, tester?", `{"decision":"addressed"}`, "speech", false},
		{"late", "What do you think, tester?", `{"decision":"addressed"}`, "timeout", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Input      string   `json:"input"`
					Tools      []string `json:"tools"`
					ToolChoice string   `json:"tool_choice"`
					Store      *bool    `json:"store"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				if req.Tools == nil || len(req.Tools) != 0 || req.ToolChoice != "none" || req.Store == nil || *req.Store {
					t.Error("the address request must be stateless and tool-free")
				}
				var input voiceAddressInput
				if err := json.Unmarshal([]byte(req.Input), &input); err != nil {
					t.Error(err)
				}
				if input.Username != "tester" || input.AccountOwner != "Account Owner (@tester)" ||
					!slices.Equal(input.WakeNames, []string{"tester", "milo", "emm"}) ||
					input.AskedBy != "Ada (@ada)" || input.Turn != tc.turn ||
					len(input.Context) != 1 || input.Context[0].Speaker != "Meera" ||
					strings.Contains(req.Input, "private-profile") {
					t.Errorf("wrong classifier context: %+v", input)
				}
				if tc.name == "shared first name" && !slices.Equal(input.OtherMatches, []string{"Milo Rae (@roommilo)"}) {
					t.Errorf("shared name context = %v", input.OtherMatches)
				}
				json.NewEncoder(w).Encode(aideTestResponse(tc.response, false))
			}))
			defer server.Close()
			m, _ := greetingModel(t)
			m.greeter.responsesURL = server.URL
			m.client.sess.Name = "Account Owner"
			m.client.sess.FirstName, m.client.sess.LastName = "Milo", "Emm"
			l := m.sh.live
			s := enableTestAide(t, &m)
			l.users = []RoomUser{{UserID: 7, Name: "Ada", Username: "ada", Raw: json.RawMessage(`{"bio":"private-profile"}`)}}
			pending := 0
			if tc.name == "shared first name" {
				l.users = append(l.users, RoomUser{UserID: 9, Name: "Milo Rae", Username: "roommilo"})
				l.aide.queue = []aideRequest{{via: "chime", queuedAt: time.Now()}}
				pending = 1
			}
			now := time.Now()
			s.history.addFrom("audio", "Meera", "The show ended.", now.Add(-time.Second), 8)
			s.history.addFrom("audio", "Binu", "A later turn finished transcribing first.", now.Add(time.Second), 9)
			entry := s.history.addFrom("audio", "Ada (@ada)", tc.turn, now, 7)
			m.voiceHeard(transcriptMsg{l: l, s: s, uid: 7, at: now, entry: entry, text: tc.turn})
			w := s.wakes[7]
			tick := voiceWakeTickMsg{l: l, s: s, uid: 7, gen: w.gen}
			cmd := m.voiceWakeDue(tick)
			if cmd == nil || w.check == nil || len(l.aide.queue) != pending || l.greetings.job != nil {
				t.Fatal("turn must wait outside the answer queue")
			}
			msg := cmd().(voiceAddressMsg)
			switch tc.invalidate {
			case "stop":
				m.voiceHeard(transcriptMsg{l: l, s: s, uid: 8, text: "tester, നിർത്തൂ"})
			case "mute":
				m.audioEvent(AudioEvent{Type: "muted", Muted: true})
				m.audioEvent(AudioEvent{Type: "muted", Muted: false})
			case "speech":
				l.levels[7] = 80
				m.recheckWhenSpeakerResumes(l)
				delete(l.levels, 7)
			case "timeout":
				msg.finishedAt = w.deadline
			}
			m.voiceAddressReceived(msg)
			job := l.greetings.job
			if tc.wantReply {
				if job == nil || job.request == nil || job.request.text != tc.turn || job.request.user.UserID != 7 {
					t.Fatalf("checked call did not commit the intended turn: %+v", job)
				}
			} else if len(l.aide.queue) != pending || job != nil || l.greetings.prep != nil {
				t.Fatal("discarded turn reached the answer path")
			}
		})
	}
}
