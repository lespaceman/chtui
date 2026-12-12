package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// Tests keep transcripts in memory unless they ask for a directory.
func TestMain(m *testing.M) {
	transcriptsDir = func() string { return "" }
	os.Exit(m.Run())
}

func TestRoomTranscriptIsKeptPerRoom(t *testing.T) {
	dir := t.TempDir()
	transcriptsDir = func() string { return dir }
	t.Cleanup(func() { transcriptsDir = func() string { return "" } })
	m, _ := greetingModel(t)
	l := m.sh.live
	first := l.room.Channel

	m.toggleAide()
	s := l.aide.session
	for i := range 30 {
		s.history.add("audio", "Ada", "turn "+string(rune('a'+i)), time.Now())
	}
	// Compaction shrinks what Aide is given, never the transcript.
	s.history.compacting = true
	m.historyCompacted(compactHistoryMsg{l: l, s: s, through: s.history.Recent[10].ID, summary: "They took turns."})
	id := s.history.add("audio", "Ada", "namaskaram", time.Now())
	s.history.setEnglish(id, "hello")
	total, opening := len(s.history.Log), s.history.Log[0].Text
	if total != 32 || len(s.history.Recent) >= total {
		t.Fatalf("log %d, recent %d", total, len(s.history.Recent))
	}

	// Turning Aide off keeps the transcript, and t still shows it.
	m.toggleAide()
	m.openAideMemory()
	if got := ansi.Strip(m.info.GetContent()); !m.showInfo || !strings.Contains(got, "turn a") || !strings.Contains(got, "English: hello") {
		t.Fatalf("kept transcript not shown with Aide off: %q", got)
	}
	m.showInfo = false

	// Turning it back on in the same room continues the same transcript.
	m.toggleAide()
	s = l.aide.session
	h := s.history
	if len(h.Log) != total+1 || h.Log[0].Text != opening || h.Summary != "They took turns." || h.Log[total-1].English != "hello" {
		t.Fatalf("transcript not continued: %d entries, summary %q", len(h.Log), h.Summary)
	}
	if h.Recent[0].ID != 12 || h.Log[total].ID != uint64(total)+1 {
		t.Fatalf("memory restored from entry %d, new entry %d", h.Recent[0].ID, h.Log[total].ID)
	}
	m.toggleAide()

	// Another room starts its own transcript and leaves the first alone.
	l.room.Channel = "bbbb2222"
	m.toggleAide()
	if n := len(l.aide.session.history.Log); n != 1 {
		t.Fatalf("new room started with %d entries", n)
	}
	m.toggleAide()
	if n := len(loadRoomHistory(transcriptPath(m.client.sess.UserID, first)).Log); n != total+1 {
		t.Fatalf("first room's transcript changed: %d entries", n)
	}
	if transcriptPath(1, "../etc") != "" {
		t.Fatal("unsafe channel became a file name")
	}
	if transcriptPath(1, first) == transcriptPath(2, first) {
		t.Fatal("two accounts in one room share a transcript file")
	}
}

func TestRoomTranscriptSurvivesFailedWrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "blocked", "room.jsonl")
	os.WriteFile(filepath.Join(dir, "blocked"), nil, 0o600) // a file where the folder should be
	h := loadRoomHistory(path)
	h.add("audio", "Ada", "one", time.Now())
	h.add("audio", "Ada", "two", time.Now())
	if h.saveErr == "" || len(h.Log) != 2 {
		t.Fatalf("failed write not reported or entries lost: %q, %d", h.saveErr, len(h.Log))
	}
	os.Remove(filepath.Join(dir, "blocked"))
	h.add("audio", "Ada", "three", time.Now())
	if got := loadRoomHistory(path); h.saveErr != "" || len(got.Log) != 3 || got.Log[0].Text != "one" || got.Log[2].ID != 3 {
		t.Fatalf("file not caught up after recovery: %q, %+v", h.saveErr, got.Log)
	}
}
