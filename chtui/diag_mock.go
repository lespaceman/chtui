package main

// A mock Clubhouse API and simulated audio for "chtui diag --mock" and the
// tests. It exists to check the diagnostic's own logic: each scenario makes
// the mock behave in a known way, and the report must say so. It says nothing
// about how the real service behaves.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"time"
)

type mockScenario struct {
	About        string
	VisibleAfter time.Duration // others see a new member only this long after it joined
	LingerAfter  time.Duration // others still see a member this long after it left
	CacheFor     time.Duration // get_channel answers are reused for this long
	FailEvery    int           // every nth get_channel fails with HTTP 500
	SlowEvery    int           // every nth get_channel takes SlowBy longer, so answers overtake each other
	SlowBy       time.Duration
	Hidden       bool // the listener is never shown to others
	Silent       bool // the audio connects but nothing is received
	JoinFails    bool // the listener's join_channel is refused
}

var mockScenarios = map[string]mockScenario{
	"consistent":    {About: "lists follow joins and leaves at once"},
	"delayed":       {About: "others see a join or leave a little late, inside the grace", VisibleAfter: 300 * time.Millisecond, LingerAfter: 300 * time.Millisecond},
	"stale":         {About: "list answers are served from a short cache", CacheFor: 350 * time.Millisecond},
	"flaky":         {About: "every third list request fails", FailEvery: 3},
	"reordered":     {About: "some list answers are slow and arrive after newer ones", SlowEvery: 3, SlowBy: 450 * time.Millisecond},
	"hidden":        {About: "the listener receives audio but is never listed for others", Hidden: true},
	"silent":        {About: "the audio connects but no audio arrives", Silent: true},
	"hidden-silent": {About: "never listed, and no audio arrives either", Hidden: true, Silent: true},
	"lingering":     {About: "the listener stays listed long after leaving", LingerAfter: time.Hour},
	"join-fails":    {About: "the listener's join is refused", JoinFails: true},
}

func mockScenarioNames() []string {
	var names []string
	for n := range mockScenarios {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

const (
	mockListenerID = 1001
	mockObserverID = 1002
	mockSpeakerID  = 1003 // someone on stage, always there
)

type mockAPI struct {
	sc     mockScenario
	mu     sync.Mutex
	joined map[int64]time.Time
	left   map[int64]time.Time
	gets   int
	cache  map[int64]mockCached
}

type mockCached struct {
	at    time.Time
	users []map[string]any
}

func (m *mockAPI) users(viewer int64, now time.Time) []map[string]any {
	out := []map[string]any{{"user_id": mockSpeakerID, "name": "Mock Speaker", "is_speaker": true}}
	for _, id := range []int64{mockListenerID, mockObserverID} {
		in, here := m.joined[id]
		gone, wasHere := m.left[id]
		show := here && (id == viewer || now.Sub(in) >= m.sc.VisibleAfter) ||
			!here && wasHere && id != viewer && now.Sub(gone) < m.sc.LingerAfter
		if id == mockListenerID && id != viewer && m.sc.Hidden {
			show = false
		}
		if show {
			out = append(out, map[string]any{"user_id": id, "name": fmt.Sprint("Mock ", id)})
		}
	}
	return out
}

func (m *mockAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reply := func(code int, v map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	var uid int64
	fmt.Sscanf(r.Header.Get("Authorization"), "Token mock-session-%d", &uid)
	if uid != mockListenerID && uid != mockObserverID {
		reply(401, map[string]any{"detail": "Invalid token."})
		return
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	switch strings.TrimPrefix(r.URL.Path, "/") {
	case "join_channel":
		if m.sc.JoinFails && uid == mockListenerID {
			reply(403, map[string]any{"success": false, "error_message": "That room is no longer available."})
			return
		}
		m.joined[uid] = now
		delete(m.left, uid)
		reply(200, map[string]any{"success": true, "channel": "mockroom", "token": fmt.Sprintf("mock-agora-token-%d-0123456789abcdef", uid), "users": m.users(uid, now)})
	case "get_channel":
		m.gets++
		if m.sc.FailEvery > 0 && m.gets%m.sc.FailEvery == 0 {
			reply(500, map[string]any{"success": false, "error_message": "mock failure for Token mock-session-secret-0123456789abcdef"})
			return
		}
		users := m.users(uid, now)
		if c, ok := m.cache[uid]; ok && now.Sub(c.at) < m.sc.CacheFor {
			users = c.users
			w.Header().Set("Age", "1")
		} else {
			m.cache[uid] = mockCached{now, users}
		}
		if m.sc.SlowEvery > 0 && m.gets%m.sc.SlowEvery == 0 {
			m.mu.Unlock()
			time.Sleep(m.sc.SlowBy) // the list was read before the wait: a stale answer on arrival
			m.mu.Lock()
		}
		reply(200, map[string]any{"success": true, "channel": "mockroom", "users": users})
	case "active_ping":
		reply(200, map[string]any{"success": true, "should_leave": false})
	case "leave_channel":
		if _, ok := m.joined[uid]; ok {
			m.left[uid] = now
		}
		delete(m.joined, uid)
		reply(200, map[string]any{"success": true})
	default:
		reply(404, map[string]any{"detail": "Not found."})
	}
}

// mockStream stands in for the audio helper as a listener: it connects, then
// reports readings every tick, with or without audio arriving.
func mockStream(tick time.Duration, receiving bool) *Stream {
	r, w := io.Pipe()
	s := &Stream{Events: make(chan AudioEvent, 64), stdin: w, done: make(chan struct{})}
	stop := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			if sc.Text() == "stop" {
				close(stop)
				return
			}
		}
	}()
	go func() {
		defer close(s.done)
		defer close(s.Events)
		s.Events <- AudioEvent{Type: "state", State: "connecting"}
		s.Events <- AudioEvent{Type: "state", State: "connected"}
		s.Events <- AudioEvent{Type: "joined"}
		t := time.NewTicker(tick)
		defer t.Stop()
		var bytes int64
		for {
			select {
			case <-stop:
				s.Events <- AudioEvent{Type: "left", Why: "stopped"}
				return
			case <-t.C:
				ev := AudioEvent{Type: "stats", RxBytes: bytes}
				if receiving {
					bytes += 2400
					ev.RxBytes, ev.RxKbps = bytes, 96
					talk := AudioEvent{Type: "speakers"}
					talk.Speakers = append(talk.Speakers, struct {
						UID   int64 `json:"uid"`
						Level int   `json:"level"`
					}{mockSpeakerID, 40})
					s.Events <- talk
					s.Events <- AudioEvent{Type: "rx-audio", UID: mockSpeakerID, Kbps: 96}
				}
				s.Events <- ev
			}
		}
	}()
	return s
}

// mockSetup starts the mock and returns a quick plan and the two accounts.
// Times are a fiftieth of the real ones so a run takes seconds.
func mockSetup(sc mockScenario) (diagConfig, *actor, *actor, func()) {
	api := &mockAPI{sc: sc, joined: map[int64]time.Time{}, left: map[int64]time.Time{}, cache: map[int64]mockCached{}}
	srv := httptest.NewServer(api)
	cfg := diagConfig{Room: "mockroom", Cycles: 2, Stay: 2400 * time.Millisecond, Away: 1200 * time.Millisecond, Settle: 400 * time.Millisecond, Linger: 1200 * time.Millisecond,
		PollEvery: 200 * time.Millisecond, PingEvery: 600 * time.Millisecond, Grace: 500 * time.Millisecond, MinAbsent: 2, AudioGap: 300 * time.Millisecond,
		Reconnect: true, ObserverAudio: true, Mock: true}
	mk := func(name string, uid int64) *actor {
		c := newClient(srv.URL)
		c.sess = &Session{UserID: uid, Name: name, Token: fmt.Sprintf("mock-session-%d", uid), DeviceID: fmt.Sprintf("MOCK-DEVICE-%d", uid)}
		return &actor{name: name, c: c, audio: func(string, string, int64, bool) (*Stream, error) {
			return mockStream(50*time.Millisecond, !sc.Silent), nil
		}}
	}
	return cfg, mk("listener", mockListenerID), mk("observer", mockObserverID), srv.Close
}
