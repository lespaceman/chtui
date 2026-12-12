package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// fakeRequestsServer answers the friend-request endpoints and records what was sent.
func fakeRequestsServer(t *testing.T) (*httptest.Server, func() map[string][]map[string]any) {
	var mu sync.Mutex
	calls := map[string][]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		path := strings.TrimPrefix(r.URL.Path, "/")
		mu.Lock()
		calls[path] = append(calls[path], body)
		mu.Unlock()
		switch path {
		case "get_followers_to_follow":
			w.Write([]byte(`{"success":true,"next_cursor":null,"users":[{"user_profile":{"user_id":7,"name":"Ada","username":"ada","photo_url":""},"subtitle":null,"logging_context":{"type":15,"entity_id":7}},{"user_profile":{"user_id":8,"name":"Alan","username":"alan"},"subtitle":"Followed by 3 friends"},{"user_profile":{"user_id":9,"name":"Grace"},"subtitle":{"title":"Libin + Lidhin","thumbnail_urls":["https://example.com/a.jpg"]}}]}`))
		case "follow", "ignore_follow":
			w.Write([]byte(`{"success":true}`))
		case "get_chat_bar":
			w.Write([]byte(`{"success":true,"users":[]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() map[string][]map[string]any { mu.Lock(); defer mu.Unlock(); return calls }
}

func TestFriendRequestsClient(t *testing.T) {
	srv, calls := fakeRequestsServer(t)
	c := newClient(srv.URL)
	c.sess = &Session{UserID: 1, Token: "t"}
	reqs, err := c.FriendRequests()
	if err != nil || len(reqs) != 3 || reqs[2].Text != "Libin + Lidhin" || reqs[0].UserID != 7 || reqs[1].Username != "alan" || reqs[1].Text != "Followed by 3 friends" || len(reqs[0].Raw) == 0 {
		t.Fatalf("FriendRequests = %+v, %v", reqs, err)
	}
	if reqs[1].LoggingContext != nil {
		t.Fatalf("missing logging context should stay nil, got %s", reqs[1].LoggingContext)
	}
	if err := c.AnswerFriendRequest(reqs[0], true); err != nil {
		t.Fatal(err)
	}
	if err := c.AnswerFriendRequest(reqs[1], false); err != nil {
		t.Fatal(err)
	}
	got := calls()
	a := got["follow"]
	if len(a) != 1 || a[0]["user_id"] != float64(7) || a[0]["source"] != float64(9) {
		t.Fatalf("follow calls = %v", a)
	}
	if lc, _ := a[0]["logging_context"].(map[string]any); lc["entity_id"] != float64(7) {
		t.Fatalf("follow did not pass the request's logging context: %v", a[0])
	}
	if r := got["ignore_follow"]; len(r) != 1 || r[0]["user_id"] != float64(8) {
		t.Fatalf("ignore_follow calls = %v", r)
	}
	if len(got["accept_follow"])+len(got["reject_follow"]) != 0 {
		t.Fatal("must not use accept_follow/reject_follow for friend requests")
	}
}

// run feeds a command's message back into the model, the way Bubble Tea would.
func run(t *testing.T, m model, cmd tea.Cmd) model {
	t.Helper()
	for cmd != nil {
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, c := range batch {
				m = run(t, m, c)
			}
			return m
		}
		switch msg.(type) {
		case requestsMsg, answerMsg, friendsMsg:
		default:
			return m // photos and the like: not part of this flow
		}
		next, c := m.Update(msg)
		m, cmd = next.(model), c
	}
	return m
}

func TestFriendRequestsTab(t *testing.T) {
	srv, calls := fakeRequestsServer(t)
	c := newClient(srv.URL)
	c.sess = &Session{UserID: 1, Name: "Me", Username: "me", Token: "t"}
	m := newModel(c, Audio{}, &shared{})
	m.clubdeck = nil
	m.width, m.height = 100, 32

	m = run(t, m, m.setTab(tabFriends))
	if !m.requestsLoaded || len(m.requests) != 3 {
		t.Fatalf("requests not loaded on opening Friends: %+v", m.requests)
	}
	if !strings.Contains(m.tabBar(), "3 requests") {
		t.Fatalf("tab bar does not count requests: %q", m.tabBar())
	}

	next, _ := m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = next.(model)
	if !m.showRequests || !strings.Contains(m.friendsView(), "Ada") {
		t.Fatal("f did not show the friend requests")
	}

	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = run(t, next.(model), cmd)
	if len(m.requests) != 2 || m.requests[0].UserID != 8 || !strings.Contains(m.note, "Ada") {
		t.Fatalf("accept did not remove Ada: %+v, note %q", m.requests, m.note)
	}
	if len(calls()["get_chat_bar"]) < 2 {
		t.Fatal("accepting did not reload the friends list")
	}

	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	m = run(t, next.(model), cmd)
	if len(m.requests) != 1 || len(calls()["ignore_follow"]) != 1 {
		t.Fatalf("decline did not go through: %+v", m.requests)
	}
	if !strings.Contains(m.friendsView(), "Libin + Lidhin") {
		t.Fatal("mutual friends subtitle not shown")
	}
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyDelete})
	m = run(t, next.(model), cmd)
	if !strings.Contains(m.friendsView(), "No friend requests") {
		t.Fatal("empty list not shown")
	}

	next, _ = m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	if next.(model).showRequests {
		t.Fatal("f did not go back to the friends")
	}
}
