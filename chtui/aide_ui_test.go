package main

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestAideToggleHintStaysVisible(t *testing.T) {
	for _, onStage := range []bool{true, false} {
		for _, username := range []string{"tester", "person_with_a_long_name"} {
			for _, width := range []int{80, 100} {
				t.Run(fmt.Sprintf("%d/stage=%t/%s", width, onStage, username), func(t *testing.T) {
					m := fakeRoom(width, 24, onStage)
					m.client.sess.Username = username
					bar := ansi.Strip(m.statusBar())
					if !strings.Contains(bar, "a AI voice") {
						t.Fatalf("Aide toggle hint missing: %q", bar)
					}
				})
			}
		}
	}
}

func TestAideKeyRespondsOnRoomTabs(t *testing.T) {
	for _, screen := range []screen{scrLive, scrRooms, scrFriends, scrPeek} {
		t.Run(fmt.Sprint(screen), func(t *testing.T) {
			m, _ := greetingModel(t)
			m.screen = screen
			if bar := ansi.Strip(m.statusBar()); !strings.Contains(bar, "a AI voice off") {
				t.Fatalf("disabled hint missing: %q", bar)
			}
			next, _ := m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
			m = next.(model)
			if s := m.sh.live.aide.session; s != nil {
				defer s.cancel()
			}
			if !m.sh.live.aide.enabled() || !strings.Contains(m.note, "AI voice on") {
				t.Fatalf("pressing a did not enable Aide visibly: note=%q err=%q", m.note, m.err)
			}
			if bar := ansi.Strip(m.statusBar()); !strings.Contains(bar, "a AI voice on") {
				t.Fatalf("enabled hint missing: %q", bar)
			}
			next, _ = m.Update(tea.KeyPressMsg{Code: '@', Text: "@"})
			m = next.(model)
			if m.screen != scrAide || m.input.Value() != "@tester " {
				t.Fatal("@ did not open the Aide request box")
			}
			m.screen = screen
			next, _ = m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
			m = next.(model)
			if m.sh.live.aide.enabled() || !strings.Contains(m.note, "AI voice off") {
				t.Fatal("pressing a again did not disable Aide visibly")
			}
		})
	}
}

func TestAideShortcutRespectsFormsAndPrompts(t *testing.T) {
	for name, setup := range map[string]func(*model){
		"request":           func(m *model) { m.ask(scrAide, "") },
		"room title":        func(m *model) { m.ask(scrNewRoom, "") },
		"help":              func(m *model) { m.showHelp = true },
		"details":           func(m *model) { m.showInfo = true },
		"devices":           func(m *model) { m.picking = true },
		"leaving":           func(m *model) { m.asking = true },
		"confirm moderator": func(m *model) { m.sh.live.confirm = &RoomUser{UserID: 2} },
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := greetingModel(t)
			setup(&m)
			if strings.Contains(ansi.Strip(m.statusBar()), "a AI voice") {
				t.Fatal("toggle hint shown during form or prompt")
			}
			next, _ := m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
			m = next.(model)
			if m.sh.live.aide.enabled() {
				m.stopAide()
				t.Fatal("typing a in a form or prompt enabled Aide")
			}
			if m.typing() && m.input.Value() != "a" {
				t.Fatal("the a key was not entered in the form")
			}
		})
	}
}

func TestAideShortcutWithoutRoomShowsInstructions(t *testing.T) {
	m := fakeRoom(80, 24, false)
	m.screen, m.sh.live = scrRooms, nil
	next, _ := m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
	m = next.(model)
	if !strings.Contains(m.note, "Join a room") {
		t.Fatalf("missing instructions: %q", m.note)
	}
}

func TestAideToggleFeedbackFitsWindow(t *testing.T) {
	for _, onStage := range []bool{true, false} {
		for _, key := range []string{"test-key", ""} {
			t.Run(fmt.Sprintf("stage=%t/key=%t", onStage, key != ""), func(t *testing.T) {
				m, _ := greetingModel(t)
				m.width, m.height, m.sh.live.onStage, m.greeter.key = 80, 24, onStage, key
				next, _ := m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
				m = next.(model)
				if s := m.sh.live.aide.session; s != nil {
					defer s.cancel()
				}
				if key == "" && !strings.Contains(m.err, "OPENAI_API_KEY") {
					t.Fatalf("missing API key instructions: %q", m.err)
				}
				if key != "" && !onStage && !strings.Contains(m.note, "on stage") {
					t.Fatalf("missing stage instructions: %q", m.note)
				}
				lines := strings.Split(m.View().Content, "\n")
				if len(lines) > m.height {
					t.Fatalf("toggle feedback pushed the UI offscreen: %d lines for %d rows", len(lines), m.height)
				}
			})
		}
	}
}
