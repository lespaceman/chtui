package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// fakeRoom builds a model sitting in a room with people on stage and in the audience.
func fakeRoom(width, height int, onStage bool) model {
	client := newClient("http://127.0.0.1:1")
	client.sess = &Session{UserID: 1, Name: "Test Person", Username: "tester", Token: "t"}
	sh := &shared{}
	m := newModel(client, Audio{}, sh)
	m.clubdeck = nil
	m.width, m.height, m.screen = width, height, scrLive
	m.device = Device{Name: "BlackHole 2ch"}
	m.rooms = []Room{{Channel: "aaaa1111", Topic: "Late night jazz ☀️ and vinyl", NumSpeakers: 3, NumAll: 30}}
	stage := []string{"Ada Lovelace", "Alan Turing", "Grace Hopper", "Edsger Dijkstra", "Barbara Liskov", "Linus T", "Margaret Hamilton", "Ken Thompson", "Radia Perlman"}
	users := []RoomUser{{UserID: 1, Name: "Test Person", IsSpeaker: onStage}}
	for i, n := range stage {
		users = append(users, RoomUser{UserID: int64(10 + i), Name: n, IsSpeaker: true, IsModerator: i == 0})
	}
	for i := range 30 {
		users = append(users, RoomUser{UserID: int64(100 + i), Name: fmt.Sprintf("Listener Number %d ✍️", i+1), IsInvitedAsSpeaker: i == 2})
	}
	sh.live = &live{room: &Room{Channel: "aaaa1111", Topic: "Late night jazz ☀️ and vinyl crackle", URL: "https://www.clubhouse.com/room/aaaa1111"},
		onStage: onStage, joined: true, listen: true, state: "connected", level: 45, users: users,
		levels: map[int64]int{10: 12, 12: 40, 14: 85}, quiet: map[int64]bool{11: true},
		stats: AudioEvent{Bytes: 512000, Kbps: 128, Channels: 2, SampleRate: 48000},
		log:   []string{"18:00:00 Entered room aaaa1111.", "18:00:01 On air: streaming \"BlackHole 2ch\"."}}
	m.frame = 7
	return m
}

// Every screen must fit the window: a line wider than the terminal wraps and breaks the layout.
func TestViewsFitTheWindow(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {100, 32}, {120, 44}, {200, 60}} {
		for _, onStage := range []bool{true, false} {
			screens := map[string]func(*model){
				"room":    func(m *model) {},
				"picked":  func(m *model) { m.selectPerson(1); m.selectPerson(1) },
				"confirm": func(m *model) { m.selectPerson(1); u := m.sh.live.stage()[0]; m.sh.live.confirm = &u },
				"leaving": func(m *model) { m.asking, m.askQuit = true, true },
				"audience pick": func(m *model) {
					for range 14 {
						m.selectPerson(1)
					}
				},
				"details": func(m *model) {
					m.openInfo("Room aaaa1111", json.RawMessage(`{"channel":"aaaa1111","channel_id":9007199254740993,"token":"secret","links":[{"url":"https://example.com/a/very/long/link/that/needs/to/wrap/around/the/column/because/it/is/long"}],"feature_flags":["A","B"],"club":null}`), "users")
				},
				"rooms": func(m *model) { m.screen = scrRooms },
				"peek":  func(m *model) { m.screen, m.peek = scrPeek, m.rooms[0]; m.peek.Users = m.sh.live.users[:6] },
				"friends": func(m *model) {
					m.screen, m.friendsLoaded = scrFriends, true
					m.friends = []Friend{{UserID: 5, Name: "Friend One", Online: true}, {UserID: 6, Name: "Friend Two", Text: "16m"}}
				},
				"picker": func(m *model) { m.picking, m.devices = true, []Device{{Name: "BlackHole 2ch"}} },
				"output picker": func(m *model) {
					m.picking, m.pickTab, m.devices = true, pickOutput, []Device{{Name: "BlackHole 2ch"}}
					m.outputs = []Device{{Name: "MacBook Pro Speakers"}, {Name: "External Headphones"}}
				},
				"input lost":       func(m *model) { m.sh.live.held = true },
				"greetings on":     func(m *model) { m.sh.live.greetings.enabled = true },
				"aide on":          func(m *model) { m.sh.live.aide.session = &aideSession{initialized: true} },
				"ask aide":         func(m *model) { m.screen = scrAide; m.input.SetValue("@tester tell a joke") },
				"greetings paused": func(m *model) { m.sh.live.greetings.enabled = true; m.sh.live.muted = true },
				"friend requests": func(m *model) {
					m.screen, m.showRequests, m.requestsLoaded = scrFriends, true, true
					m.requests = []Friend{{UserID: 7, Name: "Requester With A Rather Long Name ✍️", Username: "requester"}, {UserID: 8, Name: "Second Requester"}}
					m.answering = map[int64]bool{8: true}
				},
				"no friend requests": func(m *model) { m.screen, m.showRequests, m.requestsLoaded = scrFriends, true, true },
				"friends with requests": func(m *model) {
					m.screen, m.friendsLoaded, m.requestsLoaded = scrFriends, true, true
					m.friends = []Friend{{UserID: 5, Name: "Friend One", Online: true}}
					m.requests = []Friend{{UserID: 7, Name: "Requester"}}
				},
				"friends in a room": func(m *model) {
					m.screen, m.friendsLoaded = scrFriends, true
					m.friends = []Friend{{UserID: 5, Name: "Friend One", Online: true}, {UserID: 6, Name: "Friend Two", Text: "16m"}}
					m.sh.live.invited = map[int64]bool{6: true}
				},
				"invite up": func(m *model) {
					m.sh.live.room.Created = true
					for range 14 {
						m.selectPerson(1)
					}
				},
				"help": func(m *model) { m.showHelp = true; m.layoutHelp() },
				"gif": func(m *model) {
					m.ask(scrGif, "giphy.com link or GIF id")
					m.gifLoop, m.sh.live.gif, m.sh.live.gifLoop = true, "EIzlcxzGuqjhBVcnbD", true
				},
				"gif looping": func(m *model) { m.sh.live.gif, m.sh.live.gifLoop = "EIzlcxzGuqjhBVcnbD", true },
			}
			for name, set := range screens {
				mm := fakeRoom(size[0], size[1], onStage) // a fresh room each time: screens must not share state
				set(&mm)
				out := mm.View().Content
				lines := strings.Split(out, "\n")
				if len(lines) > size[1] {
					t.Errorf("%s at %dx%d (stage=%t): %d lines, taller than the window", name, size[0], size[1], onStage, len(lines))
				}
				for i, line := range lines {
					if w := lipgloss.Width(line); w > size[0] {
						t.Errorf("%s at %dx%d (stage=%t): line %d is %d wide", name, size[0], size[1], onStage, i, w)
					}
				}
				if dir := os.Getenv("CHTUI_DUMP"); dir != "" {
					os.WriteFile(fmt.Sprintf("%s/%s-%dx%d-%t.ansi", dir, name, size[0], size[1], onStage), []byte(out), 0o644)
				}
			}
		}
	}
}

func TestClean(t *testing.T) {
	if got := clean("Good ☀️ day\n‼️"); got != "Good ☀ day ‼" {
		t.Errorf("clean = %q", got)
	}
}

func TestRoomCode(t *testing.T) {
	for in, want := range map[string]string{"mWJKJy7n": "mWJKJy7n", " https://www.clubhouse.com/room/mWJKJy7n?utm=1 ": "mWJKJy7n", "clubhouse.com/room/abc": "abc"} {
		if got := roomCode(in); got != want {
			t.Errorf("roomCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGiphyID(t *testing.T) {
	for in, want := range map[string]string{
		"EIzlcxzGuqjhBVcnbD": "EIzlcxzGuqjhBVcnbD",
		" https://giphy.com/gifs/growthx-EIzlcxzGuqjhBVcnbD?utm=1 ":          "EIzlcxzGuqjhBVcnbD",
		"giphy.com/embed/EIzlcxzGuqjhBVcnbD":                                 "EIzlcxzGuqjhBVcnbD",
		"https://media2.giphy.com/media/v1.abc/EIzlcxzGuqjhBVcnbD/giphy.gif": "EIzlcxzGuqjhBVcnbD",
		"https://i.giphy.com/EIzlcxzGuqjhBVcnbD.gif":                         "EIzlcxzGuqjhBVcnbD",
		"https://example.com/gifs/abc":                                       "",
		"not a gif!":                                                         "",
	} {
		if got := giphyID(in); got != want {
			t.Errorf("giphyID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInfoKeepsLongIDsAndHidesSecrets(t *testing.T) {
	out := infoText(json.RawMessage(`{"channel_id":9007199254740993,"token":"s3cret","nested":{"rtm_token":"x"}}`), 80)
	if !strings.Contains(out, "9007199254740993") {
		t.Errorf("long id was rounded:\n%s", out)
	}
	if strings.Contains(out, "s3cret") || !strings.Contains(out, "hidden") {
		t.Errorf("token was not hidden:\n%s", out)
	}
}

// The make-moderator option shows only on a picked speaker we are allowed to promote.
func TestModeratorOptionOnlyWhenItApplies(t *testing.T) {
	m := fakeRoom(120, 44, true)
	if strings.Contains(m.View().Content, "make moderator") {
		t.Error("option shown with nobody picked")
	}
	m.sh.live.selected = 11 // a speaker who is not a moderator
	if strings.Contains(m.View().Content, "make moderator") {
		t.Error("option shown although we are not a moderator")
	}
	m.sh.live.room.Created = true
	if !strings.Contains(m.View().Content, "make moderator") {
		t.Error("option missing on a speaker we can promote")
	}
	for _, id := range []int64{1, 10, 100} { // ourselves, a moderator, an audience member
		m.sh.live.selected = id
		if strings.Contains(m.View().Content, "make moderator") {
			t.Errorf("option shown on user %d", id)
		}
	}
}

// The new-room screen lets you pick a house with up and down, and the id survives
// in full, since house ids use all 64 bits.
func TestNewRoomHousePicker(t *testing.T) {
	m := fakeRoom(120, 44, false)
	m.screen = scrNewRoom
	var r struct {
		Targets []struct {
			House House `json:"social_club"`
		} `json:"targets"`
	}
	if err := json.Unmarshal([]byte(`{"targets":[{"target_type":"social_club","social_club":{"social_club_id":5173960670857607553,"name":"Night Owls","num_members":31578}}]}`), &r); err != nil {
		t.Fatal(err)
	}
	m.houses, m.housesLoaded = []House{r.Targets[0].House}, true
	if !strings.Contains(m.View().Content, "none") {
		t.Error("no house should be the default")
	}
	next, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = next.(model)
	if m.house != 1 || !strings.Contains(m.View().Content, "Night Owls") {
		t.Errorf("down did not pick the house (house=%d)", m.house)
	}
	if m.houses[0].ID != 5173960670857607553 {
		t.Errorf("house id rounded: %d", m.houses[0].ID)
	}
	next, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if next.(model).house != 0 {
		t.Error("down past the last house should wrap to none")
	}
}

func TestMalayalamShapingSurvivesCleaningAndTruncation(t *testing.T) {
	for _, word := range []string{"ന്\u200d", "ക്\u200c", "ക്ഷ", "കോ"} {
		if got := clean(word + "\x1b"); got != word {
			t.Errorf("clean changed %q into %q", word, got)
		}
		if got := clip(word+" xyz", lipgloss.Width(word)+1); got != word+"…" {
			t.Errorf("clip broke %q: got %q", word, got)
		}
		if got := greetingText("X"+word, 2); got != "X" {
			t.Errorf("greetingText broke %q: got %q", word, got)
		}
		if got := heading("X" + word); !strings.Contains(got, word) {
			t.Errorf("heading inserted a style escape inside %q", word)
		}
	}
}
