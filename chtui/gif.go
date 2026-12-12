package main

import (
	"net/url"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// A GIF reaction shows a Giphy GIF on our avatar in the room for about half a
// minute. Looping sends it again just before it expires, so it stays up.

var giphyIDPattern = regexp.MustCompile(`^[A-Za-z0-9]+$`)

// giphyID accepts a bare Giphy id or a link: giphy.com/gifs/some-words-<id>,
// giphy.com/embed/<id>, media.giphy.com/media/<id>/giphy.gif, i.giphy.com/<id>.gif.
func giphyID(s string) string {
	s = strings.TrimSpace(s)
	if giphyIDPattern.MatchString(s) {
		return s
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	if host := strings.ToLower(u.Hostname()); host != "giphy.com" && !strings.HasSuffix(host, ".giphy.com") {
		return ""
	}
	parts := strings.FieldsFunc(u.Path, func(r rune) bool { return r == '/' })
	if len(parts) == 0 {
		return ""
	}
	id := parts[len(parts)-1]
	if parts[0] == "media" && len(parts) >= 3 {
		id = parts[len(parts)-2]
	} else {
		if dot := strings.LastIndex(id, "."); dot > 0 {
			id = id[:dot] // i.giphy.com/<id>.gif
		}
		id = id[strings.LastIndex(id, "-")+1:]
	}
	if !giphyIDPattern.MatchString(id) {
		return ""
	}
	return id
}

type (
	gifMsg struct {
		l       *live
		gen     int
		seconds int
		err     error
	}
	gifTickMsg struct {
		l   *live
		gen int
	}
)

// playGif shows a GIF in the current room, once or until stopped.
func (m *model) playGif(id string, loop bool) tea.Cmd {
	l := m.sh.live
	l.gifGen++ // anything still pending for an earlier GIF is now ignored
	l.gif, l.gifLoop, l.gifShown = id, loop, false
	return m.sendGif()
}

// stopGif ends a loop. The GIF on screen clears when it expires.
func (m *model) stopGif() {
	l := m.sh.live
	l.gifGen++
	l.gif, l.gifLoop = "", false
}

func (m model) sendGif() tea.Cmd {
	c, l := m.client, m.sh.live
	gen, id := l.gifGen, l.gif
	return func() tea.Msg {
		seconds, err := c.GifReaction(l.room.Channel, id)
		return gifMsg{l, gen, seconds, err}
	}
}

func gifTick(l *live, gen int, after time.Duration) tea.Cmd {
	return tea.Tick(after, func(time.Time) tea.Msg { return gifTickMsg{l, gen} })
}

// gifSent handles the answer to one send.
func (m *model) gifSent(msg gifMsg) tea.Cmd {
	l := msg.l
	if msg.err != nil {
		if l.gifLoop && l.gifShown { // it was working: keep the loop alive
			m.logf("GIF: %v. Trying again in 10s.", msg.err)
			return gifTick(l, msg.gen, 10*time.Second)
		}
		m.err = "Could not show the GIF: " + msg.err.Error()
		m.stopGif()
		return nil
	}
	if !l.gifShown {
		l.gifShown = true
		if l.gifLoop {
			m.logf("Looping GIF %s. Press g to change or stop it.", l.gif)
		} else {
			m.logf("Showing GIF %s for %ds.", l.gif, msg.seconds)
		}
	}
	wait := time.Duration(msg.seconds) * time.Second
	if l.gifLoop {
		wait = gifRefreshDelay(msg.seconds)
	}
	return gifTick(l, msg.gen, wait)
}

func gifRefreshDelay(seconds int) time.Duration {
	return max(time.Duration(seconds-2)*time.Second, 5*time.Second)
}

// gifDue fires when the GIF on screen is about to expire (loop) or has expired (once).
func (m *model) gifDue() tea.Cmd {
	if l := m.sh.live; !l.gifLoop {
		l.gif = ""
		return nil
	}
	return m.sendGif()
}
