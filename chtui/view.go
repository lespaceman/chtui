package main

import (
	_ "embed"
	"fmt"
	"image/color"
	"math"
	"strings"
	"unicode"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/clipperhouse/uax29/v2/graphemes"
)

//go:embed help.md
var helpMarkdown string

// ---------- theme ----------

var (
	pink    = lipgloss.Color("#FF5FD2")
	fuchsia = lipgloss.Color("#F25D94")
	purple  = lipgloss.Color("#7D56F4")
	indigo  = lipgloss.Color("#5A56E0")
	cyan    = lipgloss.Color("#00E5FF")
	green   = lipgloss.Color("#04B575")
	yellow  = lipgloss.Color("#FFD75F")
	red     = lipgloss.Color("#FF4672")
	cream   = lipgloss.Color("#FFFDF5")
	text    = lipgloss.Color("#DDDDE8")
	muted   = lipgloss.Color("#7C7C99")
	faint   = lipgloss.Color("#4A4A66")
	barBg   = lipgloss.Color("#26243A")

	rainbow     = []color.Color{pink, purple, cyan, purple, pink}
	levelColors = lipgloss.Blend1D(101, green, yellow, red) // quiet to loud

	base      = lipgloss.NewStyle().Foreground(text)
	dim       = lipgloss.NewStyle().Foreground(muted)
	fainter   = lipgloss.NewStyle().Foreground(faint)
	strong    = lipgloss.NewStyle().Foreground(cream).Bold(true)
	tagline   = lipgloss.NewStyle().Foreground(muted).Italic(true)
	rowActive = lipgloss.NewStyle().Foreground(cream).Background(purple).Bold(true).Padding(0, 1)
	keyStyle  = lipgloss.NewStyle().Foreground(cream).Bold(true)
	chip      = lipgloss.NewStyle().Foreground(cream).Bold(true).Padding(0, 1)
	label     = lipgloss.NewStyle().Foreground(muted).Bold(true)
	inputBox  = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(purple).Padding(0, 1)
	callout   = lipgloss.NewStyle().Border(lipgloss.ThickBorder(), false, false, false, true).PaddingLeft(1)
	cursorBar = lipgloss.NewStyle().Foreground(pink).Render("▌")
)

func newInput() textinput.Model {
	in := textinput.New()
	in.Prompt = "❯ "
	st := textinput.DefaultDarkStyles()
	st.Focused.Prompt = lipgloss.NewStyle().Foreground(pink).Bold(true)
	st.Focused.Text = lipgloss.NewStyle().Foreground(cream)
	st.Focused.Placeholder = lipgloss.NewStyle().Foreground(faint)
	in.SetStyles(st)
	in.SetWidth(44)
	return in
}

func newSpinner() spinner.Model {
	return spinner.New(spinner.WithSpinner(spinner.Dot), spinner.WithStyle(lipgloss.NewStyle().Foreground(pink)))
}

// Color whole graphemes so a style escape cannot split a shaped character.
func gradient(s string, bold bool, stops ...color.Color) string {
	iter := graphemes.FromString(s)
	var clusters []string
	for iter.Next() {
		clusters = append(clusters, iter.Value())
	}
	if len(clusters) < 2 {
		return lipgloss.NewStyle().Foreground(stops[0]).Bold(bold).Render(s)
	}
	colors := lipgloss.Blend1D(len(clusters), stops...)
	var b strings.Builder
	for i, cluster := range clusters {
		b.WriteString(lipgloss.NewStyle().Foreground(colors[i]).Bold(bold).Render(cluster))
	}
	return b.String()
}

func heading(s string) string { return gradient(s, true, pink, purple, cyan) }

func badge(s string, bg color.Color) string { return chip.Background(bg).Render(s) }

// clean prepares text that came from Clubhouse (room titles, names) for the
// terminal. It drops the invisible characters that make terminals and layout
// code disagree about width while preserving ZWJ and ZWNJ for shaping.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return ' '
		case r == 0xFE0F || r == 0xFE0E || r == 0x200B || r == 0x200E || r == 0x200F || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) || unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
}

// plural picks the word that goes with n.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// clip cleans s and shortens it to at most limit cells.
func clip(s string, limit int) string {
	s = clean(s)
	if limit <= 0 {
		return ""
	}
	return ansi.Truncate(s, limit, "…")
}

// ---------- layout ----------

func (m model) cardWidth() int  { return max(min(m.width-4, 104), 40) }
func (m model) innerWidth() int { return m.cardWidth() - 4 } // 2 cells of padding each side
func (m model) tall() bool      { return m.height >= 40 }
func (m model) short() bool     { return m.height < 30 } // no room for the banner

// chromeHeight is every row that is not card content: banner, tabs, card frame, status bar.
func (m model) chromeHeight() int {
	switch {
	case m.short():
		return 7
	case m.tall():
		return 12
	}
	return 10
}

// rowsLeft is how many content rows remain after used fixed rows.
func (m model) rowsLeft(used int) int {
	if m.err != "" || m.note != "" {
		used += 3
	}
	if l := m.sh.live; l != nil && m.screen == scrLive && (l.confirm != nil || l.selected != 0) {
		used += 2 // the line about the picked speaker
	}
	return max(m.height-m.chromeHeight()-used, 3)
}

// layoutHelp renders the help markdown for the current window size.
func (m *model) layoutHelp() {
	w := m.innerWidth()
	out := helpMarkdown
	if r, err := glamour.NewTermRenderer(glamour.WithStandardStyle("dracula"), glamour.WithWordWrap(min(w, 96))); err == nil {
		if s, err := r.Render(helpMarkdown); err == nil {
			out = strings.Trim(s, "\n")
		}
	}
	m.help.SetWidth(w)
	m.help.SetHeight(max(m.height-m.chromeHeight(), 5))
	m.help.SetContent(out)
}

func (m model) View() tea.View {
	// The card has rules above and below but no side borders. Titles and names
	// contain characters whose width terminals disagree on; with nothing drawn
	// to their right, a disagreement cannot break the frame.
	card := lipgloss.NewStyle().
		Border(lipgloss.NormalBorder(), true, false).
		BorderForegroundBlend(rainbow...).
		BorderForegroundBlendOffset(m.frame).
		Padding(1, 2).
		Width(m.cardWidth()).
		Render(m.body())

	top := lipgloss.JoinVertical(lipgloss.Center, m.tabBar(), "", card)
	if !m.short() {
		top = lipgloss.JoinVertical(lipgloss.Center, m.banner(), "", top)
	}
	page := lipgloss.Place(m.width, max(m.height-1, lipgloss.Height(top)), lipgloss.Center, lipgloss.Top, top)

	v := tea.NewView(page + "\n" + m.statusBar())
	v.AltScreen = true
	v.WindowTitle = "chtui"
	return v
}

func (m model) banner() string {
	letters := []string{"C", "H", "T", "U", "I"}
	colors := lipgloss.Blend1D(len(letters), pink, purple, cyan)
	block := lipgloss.NewStyle().Foreground(cream).Bold(true).Padding(0, 1)
	if m.tall() {
		block = block.Padding(1, 2)
	}
	tiles := make([]string, len(letters))
	for i, l := range letters {
		tiles[i] = block.Background(colors[i]).Render(l)
	}
	sparkle := []string{"✦", "✧", "⋆", "✧"}
	left := gradient(sparkle[(m.frame/3)%4]+" "+sparkle[(m.frame/3+2)%4], false, pink, purple)
	right := gradient(sparkle[(m.frame/3+1)%4]+" "+sparkle[(m.frame/3+3)%4], false, purple, cyan)
	logo := lipgloss.JoinHorizontal(lipgloss.Center, left, "  ", lipgloss.JoinHorizontal(lipgloss.Center, tiles...), "  ", right)
	return lipgloss.JoinVertical(lipgloss.Center, logo, tagline.Render("Clubhouse, on air from your terminal"))
}

// tabBar shows the tabs once signed in. The Room tab appears while in a room.
func (m model) tabBar() string {
	if m.client.sess == nil {
		return fainter.Render("sign in to begin")
	}
	rooms := fmt.Sprintf("1 Rooms %d", len(m.rooms))
	if m.feedNext != "" {
		rooms += "+"
	}
	friends := "2 Friends"
	if m.friendsLoaded {
		online := 0
		for _, f := range m.friends {
			if f.Online || f.Room() != "" {
				online++
			}
		}
		friends += fmt.Sprintf(" %d online", online)
	}
	if n := len(m.requests); n > 0 {
		friends += fmt.Sprintf(" · %d %s", n, plural(n, "request", "requests"))
	}
	names := []string{rooms, friends}
	if l := m.sh.live; l != nil {
		dot := "◌ "
		if l.onStage && l.joined {
			dot = "● "
		}
		// The room's name takes whatever width the other tabs leave.
		names = append(names, "3 "+dot+clip(l.room.Title(), min(24, max(m.width-lipgloss.Width(rooms+friends)-22, 4))))
	}
	active := m.tab()
	parts := make([]string, len(names))
	for i, n := range names {
		switch {
		case i == active && i == tabRoom && m.sh.live.onStage:
			parts[i] = badge(n, red)
		case i == active:
			parts[i] = badge(n, purple)
		default:
			parts[i] = dim.Padding(0, 1).Render(n)
		}
	}
	bar := strings.Join(parts, fainter.Render(" │ "))
	if hint := fainter.Render("   tab to switch"); lipgloss.Width(bar+hint) <= m.width-2 {
		bar += hint
	}
	return bar
}

func (m model) body() string {
	if m.asking {
		return m.leaveView()
	}
	if m.picking {
		return m.pickerView()
	}
	if m.showInfo {
		return heading(clip(m.infoTitle, m.innerWidth())) + "\n\n" + m.info.View()
	}
	if m.showHelp {
		return m.help.View()
	}
	var b strings.Builder
	switch m.screen {
	case scrBusy:
		b.WriteString(m.spinner.View() + " " + gradient(m.busy, false, cream, pink))
	case scrSignIn:
		b.WriteString(heading("Sign in to Clubhouse") + "\n\n" + m.list(m.signInChoices(), nil, m.cursor))
	case scrPhone:
		b.WriteString(heading("What's your number?") + "\n" + dim.Render("With the country code. Clubhouse will text you a code.") + "\n\n" + m.inputView())
	case scrCode:
		b.WriteString(heading("Check your phone") + "\n" + dim.Render("Enter the code sent to ") + strong.Render(m.phone) + "\n\n" + m.inputView())
	case scrRooms:
		b.WriteString(heading("Live on your feed") + "\n\n")
		if len(m.rooms) == 0 {
			b.WriteString(dim.Render("Nothing live right now. Press ") + keyStyle.Render("n") + dim.Render(" to start a room.") + "\n")
		}
		titles, details := make([]string, len(m.rooms)), make([]string, len(m.rooms))
		for i, r := range m.rooms {
			titles[i] = r.Title()
			details[i] = fmt.Sprintf("◉ %d on stage · %d here · %s", r.NumSpeakers, r.NumAll, r.Channel)
		}
		b.WriteString(m.list(titles, details, m.cursor))
		switch {
		case m.loadingMore:
			b.WriteString("  " + m.spinner.View() + dim.Render(" Loading more rooms…") + "\n")
		case m.feedNext != "":
			b.WriteString(fainter.Render("  More rooms available: press ") + keyStyle.Render("m") + fainter.Render(" or keep scrolling down.") + "\n")
		case len(m.rooms) > 0:
			b.WriteString(fainter.Render("  That is every room on your feed.") + "\n")
		}
	case scrFriends:
		b.WriteString(m.friendsView())
	case scrRoomCode:
		b.WriteString(heading("Which room?") + "\n" + dim.Render("Paste a room code or a clubhouse.com/room link.") + "\n\n" + m.inputView())
	case scrNewRoom:
		b.WriteString(heading("Start a room") + "\n" + dim.Render("Give it a title.") + "\n\n" + m.inputView() + "\n\n")
		b.WriteString(label.Render("OPEN TO  "))
		for i, p := range privacyLevels {
			if i == m.privacy {
				b.WriteString(badge(p, fuchsia) + " ")
			} else {
				b.WriteString(fainter.Render(" "+p+" ") + " ")
			}
		}
		b.WriteString("\n\n" + label.Render("IN HOUSE ") + m.houseView())
	case scrGif:
		b.WriteString(heading("Show a GIF") + "\n" + dim.Render("Paste a Giphy link or id. It shows on your photo in the room for about 30 seconds.") + "\n\n" + m.inputView() + "\n\n")
		b.WriteString(label.Render("PLAY  "))
		for i, p := range []string{"once", "in a loop"} {
			if (i == 1) == m.gifLoop {
				b.WriteString(badge(p, fuchsia) + " ")
			} else {
				b.WriteString(fainter.Render(" "+p+" ") + " ")
			}
		}
		if l := m.sh.live; l != nil && l.gifLoop {
			b.WriteString("\n\n" + dim.Render("Looping ") + strong.Render(clip(l.gif, 30)) + dim.Render(" now. Press ") + keyStyle.Render("enter") + dim.Render(" with nothing typed to stop it."))
		}
	case scrAide:
		b.WriteString(heading("Ask the AI voice") + "\n" + dim.Render("Ask a question, request a joke, or search the web.") + "\n\n" + m.inputView() + "\n\n" + dim.Render("The AI reply will be spoken aloud. Press b afterward for sources.") + "\n" + dim.Render("Web search only. No access to your computer or private data."))
	case scrPeek:
		b.WriteString(m.peekView())
	case scrLive:
		b.WriteString(m.liveView())
	}

	out := strings.TrimRight(b.String(), "\n")
	if m.note != "" {
		out += "\n\n" + callout.BorderForeground(green).Foreground(green).Width(m.innerWidth()).Render(m.note)
	}
	if m.err != "" {
		out += "\n\n" + callout.BorderForeground(red).Foreground(red).Width(m.innerWidth()).Render(m.err)
	}
	return out
}

func (m model) inputView() string {
	return inputBox.Width(min(m.innerWidth(), 52)).Render(m.input.View())
}

// list renders rows with the cursor row highlighted, scrolled so the cursor stays visible.
// details, if given, adds a second dim line under each row.
func (m model) list(rows, details []string, cursor int) string {
	per := 1
	if details != nil {
		per = 2
	}
	visible := max(m.rowsLeft(5)/per, 3) // 5: heading, blank, two scroll hints, footer line
	start := 0
	if cursor >= visible {
		start = cursor - visible + 1
	}
	end := min(start+visible, len(rows))
	w := m.innerWidth()

	var b strings.Builder
	if start > 0 {
		b.WriteString(fainter.Render(fmt.Sprintf("  ↑ %d more", start)) + "\n")
	}
	for i := start; i < end; i++ {
		row := clip(rows[i], w-6)
		if i == cursor {
			b.WriteString(cursorBar + rowActive.Render(row) + "\n")
		} else {
			b.WriteString("  " + base.Render(row) + "\n")
		}
		if details != nil {
			b.WriteString("  " + dim.Render(clip(details[i], w-4)) + "\n")
		}
	}
	if end < len(rows) {
		b.WriteString(fainter.Render(fmt.Sprintf("  ↓ %d more", len(rows)-end)) + "\n")
	}
	return b.String()
}

// ---------- friends ----------

func (m model) friendsView() string {
	if m.showRequests {
		return m.requestsView()
	}
	var b strings.Builder
	b.WriteString(heading("Friends"))
	if m.loadingFriends {
		b.WriteString("  " + m.spinner.View())
	}
	if n := len(m.requests); n > 0 {
		b.WriteString("  " + lipgloss.NewStyle().Foreground(pink).Render(fmt.Sprintf("%d friend %s", n, plural(n, "request", "requests"))) + fainter.Render(" · f to see"))
	}
	b.WriteString("\n\n")
	if !m.friendsLoaded {
		if !m.loadingFriends {
			b.WriteString(dim.Render("Press r to load your friends."))
		}
		return b.String()
	}
	if len(m.friends) == 0 {
		return b.String() + dim.Render("No friends to show yet.")
	}
	w := m.innerWidth()
	visible := max((m.rowsLeft(4)+1)/3, 2) // each friend takes two rows and a gap
	start := 0
	if m.fcursor >= visible {
		start = m.fcursor - visible + 1
	}
	end := min(start+visible, len(m.friends))
	if start > 0 {
		b.WriteString(fainter.Render(fmt.Sprintf("  ↑ %d more", start)) + "\n")
	}
	for i := start; i < end; i++ {
		f := m.friends[i]
		photo := strings.Split(m.av.render(f.PhotoURL, f.UserID, f.Name, 4, 2), "\n")
		bar, name := " ", base.Bold(true).Render(clip(f.Name, w-30))
		if i == m.fcursor {
			bar, name = cursorBar, rowActive.Render(clip(f.Name, w-30))
		}
		handle := ""
		if f.Username != "" {
			handle = fainter.Render(" @" + clip(f.Username, 20))
		}
		var status string
		switch {
		case f.Room() != "":
			where := f.Channel.Title
			if where == "" {
				where = "room " + f.Room()
			}
			status = lipgloss.NewStyle().Foreground(green).Render("● In a room ") + base.Render(clip(where, w-36))
			if i == m.fcursor {
				status += fainter.Render("  enter to preview")
			}
		case f.Online:
			status = lipgloss.NewStyle().Foreground(green).Render("● Online")
		case f.Text != "":
			status = dim.Render("○ Active " + clip(f.Text, 12) + " ago")
		default:
			status = fainter.Render("○ Offline")
		}
		if l := m.sh.live; l != nil {
			switch {
			case l.invited[f.UserID]:
				status += lipgloss.NewStyle().Foreground(pink).Render("  ✓ invited")
			case i == m.fcursor && f.Room() != l.room.Channel:
				status += fainter.Render("  v to invite")
			}
		}
		b.WriteString(bar + photo[0] + " " + name + handle + "\n")
		b.WriteString(bar + photo[1] + " " + status + "\n")
		if i < end-1 {
			b.WriteString("\n") // keeps neighbouring photos apart
		}
	}
	if end < len(m.friends) {
		b.WriteString(fainter.Render(fmt.Sprintf("  ↓ %d more", len(m.friends)-end)) + "\n")
	}
	return b.String()
}

// requestsView lists the people asking to be the caller's friend.
func (m model) requestsView() string {
	var b strings.Builder
	b.WriteString(heading("Friend requests"))
	if m.loadingRequests {
		b.WriteString("  " + m.spinner.View())
	}
	b.WriteString("\n\n")
	if !m.requestsLoaded {
		if !m.loadingRequests {
			b.WriteString(dim.Render("Press r to load your friend requests."))
		}
		return b.String()
	}
	if len(m.requests) == 0 {
		return b.String() + dim.Render("No friend requests right now. Press f to go back to your friends.")
	}
	w := m.innerWidth()
	visible := max((m.rowsLeft(4)+1)/3, 2) // each request takes two rows and a gap
	start := 0
	if m.rcursor >= visible {
		start = m.rcursor - visible + 1
	}
	end := min(start+visible, len(m.requests))
	if start > 0 {
		b.WriteString(fainter.Render(fmt.Sprintf("  ↑ %d more", start)) + "\n")
	}
	for i := start; i < end; i++ {
		f := m.requests[i]
		photo := strings.Split(m.av.render(f.PhotoURL, f.UserID, f.Name, 4, 2), "\n")
		bar, name := " ", base.Bold(true).Render(clip(f.Name, w-30))
		if i == m.rcursor {
			bar, name = cursorBar, rowActive.Render(clip(f.Name, w-30))
		}
		handle := ""
		if f.Username != "" {
			handle = fainter.Render(" @" + clip(f.Username, 20))
		}
		status := dim.Render("Wants to be your friend")
		if f.Text != "" {
			status = dim.Render("Wants to be your friend · " + clip(f.Text, max(w-72, 10)))
		}
		switch {
		case m.answering[f.UserID]:
			status = fainter.Render("Answering…")
		case i == m.rcursor && w >= 66:
			status += fainter.Render("  enter to accept · del to decline")
		}
		b.WriteString(bar + photo[0] + " " + name + handle + "\n")
		b.WriteString(bar + photo[1] + " " + status + "\n")
		if i < end-1 {
			b.WriteString("\n")
		}
	}
	if end < len(m.requests) {
		b.WriteString(fainter.Render(fmt.Sprintf("  ↓ %d more", len(m.requests)-end)) + "\n")
	}
	return b.String()
}

// ---------- leaving ----------

// leaveView asks whether to end the room for everyone or only leave it.
func (m model) leaveView() string {
	l := m.sh.live
	w := m.innerWidth()
	others := max(len(l.users)-1, 0)
	then := ""
	if m.askQuit {
		then = ", then quit chtui"
	}
	var b strings.Builder
	b.WriteString(heading("Leaving "+clip(l.room.Title(), w-12)) + "\n")
	who := fmt.Sprintf("%d other people are in this room.", others)
	switch others {
	case 0:
		who = "Nobody else is in this room."
	case 1:
		who = "One other person is in this room."
	}
	b.WriteString(dim.Render(who+" You can end it for everyone or just step out.") + "\n\n")
	b.WriteString(badge("e", red) + " " + strong.Render("End the room") + dim.Render(" for everyone"+then) + "\n\n")
	b.WriteString(badge("l", indigo) + " " + strong.Render("Leave") + dim.Render(" and keep the room open"+then) + "\n\n")
	b.WriteString(chip.Foreground(muted).Render("esc") + " " + dim.Render("Stay in the room"))
	return b.String()
}

// ---------- input picker ----------

func (m model) inputLine() string {
	if m.device.Name == "" {
		return label.Render("INPUT  ") + dim.Render("not chosen yet") + fainter.Render("  · d to choose")
	}
	return label.Render("INPUT  ") + strong.Render(clip(m.device.Name, m.innerWidth()-26)) + fainter.Render("  · d to change")
}

func (m model) pickerView() string {
	var b strings.Builder
	for i, t := range []string{"INPUT", "OUTPUT"} {
		if i == m.pickTab {
			b.WriteString(badge(t, fuchsia) + " ")
		} else {
			b.WriteString(fainter.Render(" "+t+" ") + " ")
		}
	}
	b.WriteString(fainter.Render(" tab to switch") + "\n\n")
	devices, current, cursor, kind := m.devices, m.device.Name, m.pickCursor, "inputs"
	tip := "To send what the Mac is playing, route it into a loopback device such as BlackHole and pick that."
	switch m.pickTab {
	case pickOutput:
		devices, current, cursor, kind = m.outputs, m.output, m.outCursor, "outputs"
		tip = "To hear the room without sending it back in, pick your headphones or speakers here, never the loopback device or a Multi-Output Device that contains it."
		b.WriteString(heading("Where should the room play?") + "\n")
		if current == "" {
			b.WriteString(dim.Render("Nothing chosen: the room plays on the Mac's default output.") + "\n")
		}
	default:
		b.WriteString(heading("What should go on air?") + "\n")
		if l := m.sh.live; l != nil && l.onStage {
			b.WriteString(dim.Render("The stream switches as soon as you choose. Nobody is disconnected.") + "\n")
		}
	}
	b.WriteString("\n")
	switch {
	case m.devices == nil:
		b.WriteString(m.spinner.View() + " " + dim.Render("Looking for audio devices…") + "\n")
	case len(devices) == 0:
		b.WriteString(dim.Render("No audio "+kind+" found.") + "\n")
	default:
		w := m.innerWidth()
		for i, d := range devices {
			name := clip(d.Name, w-16)
			tag := ""
			if d.Name == current {
				tag = "  current"
			}
			if i == cursor {
				b.WriteString(cursorBar + rowActive.Render(name+tag) + "\n")
			} else {
				b.WriteString("  " + base.Render(name) + lipgloss.NewStyle().Foreground(green).Render(tag) + "\n")
			}
		}
	}
	b.WriteString("\n" + dim.Width(m.innerWidth()).Render(tip))
	out := b.String()
	if m.err != "" {
		out += "\n\n" + callout.BorderForeground(red).Foreground(red).Width(m.innerWidth()).Render(m.err)
	}
	return out
}

// ---------- people ----------

const (
	tileRows = 7  // a stage tile is this many lines tall, name included
	tileW    = 10 // a stage tile: 8-cell photo inside a frame
	cellW    = 24 // an audience cell: 4-cell photo and a name
)

// bars is the little equalizer drawn into the frame of someone who is talking.
func bars(level, frame int, uid int64) string {
	const glyphs = "▁▂▃▄▅▆▇█"
	amp := math.Min(float64(level)/60, 1)
	var b strings.Builder
	for i := range tileW - 2 {
		wobble := 0.35 + 0.65*math.Abs(math.Sin(float64(frame)*0.9+float64(i)*1.7+float64(uid%97)))
		b.WriteString(string([]rune(glyphs)[min(int(amp*wobble*8), 7)]))
	}
	return b.String()
}

// tile draws one person on stage: their photo in a frame, and their name.
// While they talk the frame turns heavy, takes the colour of their volume,
// and its bottom edge becomes a moving equalizer.
func (m model) tilesPerRow() int { return max((m.innerWidth()+1)/(tileW+1), 1) }
func (m model) cellsPerRow() int { return max(m.innerWidth()/cellW, 1) }

func (m model) tile(u RoomUser, level int, quiet, me, selected bool) string {
	photo := strings.Split(m.av.render(u.PhotoURL, u.UserID, u.Name, tileW-2, 4), "\n")
	talking := level >= 6 && !quiet
	frame := fainter
	tl, tr, bl, br, hz, vt := "╭", "╮", "╰", "╯", "─", "│"
	bottom := strings.Repeat(hz, tileW-2)
	if selected {
		frame = lipgloss.NewStyle().Foreground(pink).Bold(true)
	}
	if talking {
		frame = lipgloss.NewStyle().Foreground(levelColors[min(level*2, 100)]).Bold(true)
		tl, tr, bl, br, hz, vt = "┏", "┓", "┗", "┛", "━", "┃"
		bottom = bars(level, m.frame, u.UserID)
	}
	var b strings.Builder
	b.WriteString(frame.Render(tl+strings.Repeat(hz, tileW-2)+tr) + "\n")
	for _, line := range photo {
		b.WriteString(frame.Render(vt) + line + frame.Render(vt) + "\n")
	}
	b.WriteString(frame.Render(bl+bottom+br) + "\n")

	mark := ""
	if u.IsModerator {
		mark += "★"
	}
	if quiet {
		mark += "⊘"
	}
	if mark != "" {
		mark += " "
	}
	style := base
	switch {
	case talking:
		style = lipgloss.NewStyle().Foreground(green).Bold(true)
	case me:
		style = lipgloss.NewStyle().Foreground(pink).Bold(true)
	case quiet:
		style = dim
	}
	name := lipgloss.NewStyle().Foreground(yellow).Render(mark) + style.Render(clip(firstName(u.Name), tileW-lipgloss.Width(mark)))
	if selected { // the picked speaker's name is shown as a highlighted bar
		name = lipgloss.NewStyle().Foreground(cream).Background(purple).Bold(true).Render(clip(mark+firstName(u.Name), tileW))
	}
	b.WriteString(lipgloss.NewStyle().Width(tileW).Align(lipgloss.Center).Render(name))
	return b.String()
}

func firstName(name string) string {
	if f := strings.Fields(clean(name)); len(f) > 0 {
		return f[0]
	}
	return name
}

// cell draws one person in the audience: a small photo and their name.
func (m model) cell(u RoomUser, me, selected bool) string {
	photo := strings.Split(m.av.render(u.PhotoURL, u.UserID, u.Name, 4, 2), "\n")
	name := base.Render(clip(u.Name, cellW-7))
	tag := ""
	switch {
	case me:
		name = lipgloss.NewStyle().Foreground(pink).Bold(true).Render(clip(u.Name, cellW-7))
		tag = dim.Render("you")
	case u.IsInvitedAsSpeaker:
		tag = lipgloss.NewStyle().Foreground(yellow).Render("invited up")
	case u.IsModerator:
		tag = lipgloss.NewStyle().Foreground(yellow).Render("★ mod")
	}
	if selected {
		name = lipgloss.NewStyle().Foreground(cream).Background(purple).Bold(true).Render(clip(u.Name, cellW-7))
	}
	return lipgloss.NewStyle().Width(cellW).Render(photo[0] + " " + name + "\n" + photo[1] + " " + tag)
}

// grid lays blocks out in rows of perRow and returns the lines. gap goes
// between blocks in a row; spaced puts an empty line between rows.
func grid(blocks []string, perRow int, gap string, spaced bool) []string {
	var lines []string
	for i := 0; i < len(blocks); i += perRow {
		if spaced && i > 0 {
			lines = append(lines, "")
		}
		row := make([]string, 0, perRow*2)
		for j, blk := range blocks[i:min(i+perRow, len(blocks))] {
			if j > 0 {
				row = append(row, gap)
			}
			row = append(row, blk)
		}
		lines = append(lines, strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, row...), "\n")...)
	}
	return lines
}

// peopleLines draws everyone in the room: the stage as photo tiles, the
// audience as a grid of small photos. stageTotal and audienceTotal are the
// head counts to show, which can exceed the people we have names for.
func (m model) peopleLines(users []RoomUser, stageTotal, audienceTotal int, emptyAudience string) []string {
	me := int64(0)
	if m.client.sess != nil {
		me = m.client.sess.UserID
	}
	l := m.sh.live
	if m.screen != scrLive {
		l = nil // a preview: nobody's sound to show
	}
	var stage, audience []string
	for _, u := range users {
		if !u.IsSpeaker {
			audience = append(audience, m.cell(u, u.UserID == me, l != nil && u.UserID == l.selected))
			continue
		}
		level, quiet, selected := 0, false, false
		if l != nil {
			selected = u.UserID == l.selected
			level, quiet = l.levels[u.UserID], l.quiet[u.UserID]
			if u.UserID == me {
				level, quiet = l.level, l.muted
			}
		}
		stage = append(stage, m.tile(u, level, quiet, u.UserID == me, selected))
	}
	lines := []string{badge(fmt.Sprintf("ON STAGE %d", max(stageTotal, len(stage))), fuchsia)}
	if len(stage) == 0 {
		lines = append(lines, dim.Render("Nobody on stage."))
	}
	lines = append(lines, grid(stage, m.tilesPerRow(), " ", false)...)
	if extra := stageTotal - len(stage); extra > 0 && len(stage) > 0 {
		lines = append(lines, fainter.Render(fmt.Sprintf("and %d more on stage", extra)))
	}
	lines = append(lines, "", badge(fmt.Sprintf("AUDIENCE %d", max(audienceTotal, len(audience))), indigo))
	if len(audience) == 0 {
		lines = append(lines, dim.Render(emptyAudience))
	}
	return append(lines, grid(audience, m.cellsPerRow(), "", true)...)
}

// roomRows is how many rows the people area of the room gets.
func (m model) roomRows() int {
	if m.short() { // the activity log is hidden
		return m.rowsLeft(4)
	}
	return m.rowsLeft(7)
}

// roomScrollMax is the furthest the people area can scroll.
func (m model) roomScrollMax() int {
	l := m.sh.live
	if l == nil {
		return 0
	}
	return max(len(m.peopleLines(l.users, 0, 0, ""))-m.roomRows()+1, 0)
}

// ---------- preview ----------

func (m model) peekView() string {
	r := m.peek
	w := m.innerWidth()
	var b strings.Builder
	title := r.Title()
	if r.Topic == "" && r.SocialClub == nil {
		title = "Room " + r.Channel
	}
	b.WriteString(heading(clip(title, w-12)) + "  " + fainter.Render(r.Channel) + "\n")
	var meta []string
	if t := r.PrivacySettings.DisplayText; t != "" {
		meta = append(meta, t)
	}
	if link, _, _ := strings.Cut(r.URL, "?"); link != "" {
		meta = append(meta, link)
	}
	if len(meta) > 0 {
		b.WriteString(dim.Render(clip(strings.Join(meta, " · "), w)) + "\n")
	}
	if m.peekFriend != "" {
		b.WriteString(lipgloss.NewStyle().Foreground(green).Render("● ") + base.Render(clip(m.peekFriend, w-20)+" is in this room.") + "\n")
	}
	b.WriteString("\n")

	if r.NumAll == 0 && len(r.Users) == 0 {
		b.WriteString(dim.Width(w).Render("This room is not on your feed, so there is no preview. Join to see who is here.") + "\n")
	} else {
		lines := m.peopleLines(r.Users, r.NumSpeakers, r.NumAll-r.NumSpeakers, "Names show up once you join.")
		if keep := m.rowsLeft(11); len(lines) > keep {
			lines = lines[:keep]
		}
		b.WriteString(strings.Join(lines, "\n") + "\n")
		b.WriteString("\n" + fainter.Width(w).Render("Clubhouse only shares a few names before you join. Everyone appears inside the room.") + "\n")
	}

	b.WriteString("\n" + m.inputLine() + "\n\n")
	if l := m.sh.live; l != nil && l.room.Channel != r.Channel {
		b.WriteString(dim.Render("Joining leaves ") + base.Render(clip(l.room.Title(), 30)) + dim.Render(" first.") + "\n")
	}
	b.WriteString(badge("enter", green) + base.Render(" Join, ready to speak") + "    " + badge("l", indigo) + base.Render(" Join as a listener"))
	return b.String()
}

// ---------- in the room ----------

func (m model) liveView() string {
	l := m.sh.live
	w := m.innerWidth()
	var b strings.Builder

	sound := "room sound on"
	if !l.listen {
		sound = "room sound off"
	}
	gif := ""
	switch {
	case l.gif != "" && l.gifLoop:
		gif = "  ·  GIF ↻"
	case l.gif != "":
		gif = "  ·  GIF"
	}
	b.WriteString(m.onAirBadge() + "  " + heading(clip(l.room.Title(), w-52-lipgloss.Width(gif))) + "  " + fainter.Render(l.room.Channel+"  ·  "+sound+" (p)"+gif) + "\n")

	if l.onStage {
		s := l.stats
		stats := dim.Render("connecting…")
		if s.Bytes > 0 {
			format := ""
			if s.Channels > 0 {
				format = fmt.Sprintf(" · %s %dk", map[bool]string{true: "stereo", false: "mono"}[s.Channels == 2], s.SampleRate/1000)
			}
			stats = dim.Render(fmt.Sprintf("%.0f kbps%s · loss %.0f%% · %.0f ms", s.Kbps, format, s.Loss, s.RTT))
		}
		b.WriteString(m.inputLine() + "\n")
		b.WriteString(label.Render("LEVEL  ") + m.meter(max(min(w-56, 30), 8)) + "  " + stats + "\n")
	} else {
		hint := dim.Render("Press ") + keyStyle.Render("h") + dim.Render(" to raise your hand, or ") + keyStyle.Render("s") + dim.Render(" to step on stage if it is open.")
		switch {
		case l.promoting:
			hint = m.spinner.View() + dim.Render(" Going on stage…")
		case l.handUp:
			hint = lipgloss.NewStyle().Foreground(yellow).Render("✋ Your hand is up.") + dim.Render(" Press s to go on air once you are invited.")
		}
		b.WriteString(dim.Render("You are in the audience. Nothing is being streamed.") + "\n" + hint + "\n")
	}
	b.WriteString(dim.Render(clip(m.greetingStatus()+" · "+m.aideStatus(), w)) + "\n")

	lines := m.peopleLines(l.users, 0, 0, "Nobody in the audience.")
	rows := m.roomRows()
	if len(lines) > rows {
		start := min(m.scroll, len(lines)-rows+1)
		shown := lines[start : start+rows-1]
		b.WriteString(strings.Join(shown, "\n") + "\n")
		b.WriteString(fainter.Render(fmt.Sprintf("↑/↓ scroll · rows %d–%d of %d", start+1, start+rows-1, len(lines))) + "\n")
	} else {
		b.WriteString(strings.Join(lines, "\n") + "\n")
	}

	switch {
	case l.confirm != nil:
		ask := fmt.Sprintf("Make %s a moderator? They will be able to mute and remove people and end the room.", clip(l.confirm.Name, 30))
		b.WriteString("\n" + callout.BorderForeground(yellow).Foreground(yellow).Render(clip(ask, w-22)) + "  " + keyStyle.Render("y") + dim.Render(" yes · ") + keyStyle.Render("n") + dim.Render(" no") + "\n")
	case l.selected != 0:
		u, _ := l.picked()
		keys := keyStyle.Render("i") + dim.Render(" details · ") + keyStyle.Render("esc") + dim.Render(" clear")
		switch {
		case m.canPromote(u):
			keys = keyStyle.Render("enter") + dim.Render(" make moderator · ") + keys
		case m.canInviteUp(u):
			keys = keyStyle.Render("enter") + dim.Render(" invite to stage · ") + keys
		}
		b.WriteString("\n" + callout.BorderForeground(pink).Foreground(text).Render(clip(u.Name, w-52)) + dim.Render("  ·  ") + keys + "\n")
	}

	if len(l.log) > 0 && !m.short() {
		b.WriteString("\n")
		for _, line := range l.log[max(len(l.log)-2, 0):] {
			b.WriteString(fainter.Render("│ ") + dim.Render(clip(line, w-2)) + "\n")
		}
	}
	return b.String()
}

func (m model) onAirBadge() string {
	l := m.sh.live
	dot := "●"
	if (m.frame/5)%2 == 1 {
		dot = "○"
	}
	switch {
	case !l.joined:
		return badge(m.spinner.View()+"CONNECTING", purple)
	case !l.onStage:
		return badge("◌ IN AUDIENCE", indigo)
	case l.held && !l.muted:
		return chip.Background(yellow).Foreground(lipgloss.Color("#1A1A1A")).Render("! INPUT LOST")
	case l.muted:
		return chip.Background(yellow).Foreground(lipgloss.Color("#1A1A1A")).Render("Ⅱ MUTED")
	default:
		return badge(dot+" ON AIR", red)
	}
}

// meter draws the input level as a green-to-red bar.
func (m model) meter(width int) string {
	l := m.sh.live
	filled := min(l.level*width/100, width)
	var b strings.Builder
	for i := range width {
		if i < filled {
			b.WriteString(lipgloss.NewStyle().Foreground(levelColors[i*100/width]).Render("█"))
		} else {
			b.WriteString(fainter.Render("░"))
		}
	}
	out := b.String() + " " + strong.Render(fmt.Sprintf("%3d%%", l.level))
	if l.joined && l.level == 0 {
		out += dim.Render(" silence")
	}
	return out
}

// ---------- status bar ----------

func (m model) keys() [][2]string {
	keys := m.screenKeys()
	if m.roomShortcuts() {
		state := "off"
		if m.sh.live.aide.enabled() {
			state = "on"
		}
		// These must survive footer truncation, even with a long account name.
		voiceKeys := [][2]string{{"a", "AI voice " + state}}
		if m.sh.live.aide.enabled() {
			chime := "chime-in off"
			if m.sh.live.aide.session.chime {
				chime = "chime-in on"
			}
			voiceKeys = append(voiceKeys, [2]string{"t", "transcript"}, [2]string{"y", chime})
			if l := m.sh.live; (l.greetings.job != nil && l.greetings.job.request != nil) || len(l.aide.queue) > 0 || l.greetings.prep != nil {
				voiceKeys = append(voiceKeys, [2]string{"x", "stop/clear"})
			}
		}
		if m.sh.live.aide.lastReply != nil {
			voiceKeys = append(voiceKeys, [2]string{"b", "reply/sources"})
		}
		voiceKeys = append(voiceKeys, [2]string{"@", "ask AI voice"})
		keys = append(voiceKeys, keys...)
	}
	return keys
}

func (m model) screenKeys() [][2]string {
	if m.asking {
		return [][2]string{{"e", "end the room"}, {"l", "leave it open"}, {"esc", "stay"}}
	}
	if m.picking {
		return [][2]string{{"↑/↓", "move"}, {"enter", "use this"}, {"tab", "input or output"}, {"esc", "cancel"}}
	}
	if m.showInfo && m.infoTitle == aideMemoryTitle {
		return [][2]string{{"e", "toggle English"}, {"↑/↓", "scroll"}, {"esc", "close"}}
	}
	if m.showHelp || m.showInfo {
		return [][2]string{{"↑/↓", "scroll"}, {"esc", "close"}}
	}
	switch m.screen {
	case scrSignIn:
		return [][2]string{{"↑/↓", "move"}, {"enter", "choose"}, {"q", "quit"}}
	case scrPhone:
		return [][2]string{{"enter", "send code"}, {"esc", "back"}}
	case scrCode:
		return [][2]string{{"enter", "sign in"}, {"esc", "change number"}}
	case scrRooms:
		return [][2]string{{"enter", "preview"}, {"i", "details"}, {"tab", "friends"}, {"c", "room code"}, {"n", "new room"}, {"m", "more"}, {"d", "input"}, {"r", "refresh"}, {"o", "sign out"}, {"?", "help"}, {"q", "quit"}}
	case scrFriends:
		if m.showRequests {
			return [][2]string{{"enter", "accept"}, {"del", "decline"}, {"i", "details"}, {"f", "friends"}, {"r", "refresh"}, {"?", "help"}, {"q", "quit"}}
		}
		return [][2]string{{"enter", "preview their room"}, {"v", "invite to your room"}, {"f", "requests"}, {"i", "details"}, {"tab", "next tab"}, {"r", "refresh"}, {"d", "input"}, {"?", "help"}, {"q", "quit"}}
	case scrRoomCode:
		return [][2]string{{"enter", "continue"}, {"esc", "back"}}
	case scrNewRoom:
		return [][2]string{{"enter", "continue"}, {"tab", "who can join"}, {"↑↓", "house"}, {"esc", "back"}}
	case scrGif:
		return [][2]string{{"enter", "show it"}, {"tab", "once or loop"}, {"esc", "back"}}
	case scrAide:
		return [][2]string{{"enter", "ask AI voice aloud"}, {"esc", "back"}}
	case scrPeek:
		return [][2]string{{"enter", "join on air"}, {"l", "listen"}, {"i", "details"}, {"d", "input"}, {"r", "refresh"}, {"esc", "back"}, {"?", "help"}}
	case scrLive:
		if m.sh.live.confirm != nil {
			return [][2]string{{"y", "make moderator"}, {"n", "cancel"}}
		}
		if !m.sh.live.onStage {
			return [][2]string{{"h", "raise hand"}, {"s", "go on stage"}, {"←/→", "pick person"}, {"i", "details"}, {"g", "gif"}, {"v", "invite"}, {"p", "room sound"}, {"tab", "tabs"}, {"d", "audio devices"}, {"q", "leave"}, {"?", "help"}}
		}
		return [][2]string{{"m", "mute"}, {"w", "greetings"}, {"←/→", "pick person"}, {"i", "details"}, {"g", "gif"}, {"v", "invite"}, {"d", "audio devices"}, {"p", "room sound"}, {"tab", "tabs"}, {"q", "leave"}, {"?", "help"}}
	}
	return [][2]string{{"ctrl+c", "quit"}}
}

func (m model) statusBar() string {
	left := badge("CHTUI", fuchsia)
	who := "signed out"
	if s := m.client.sess; s != nil {
		who = clean(s.Name)
		if s.Username != "" {
			who = "@" + s.Username
		}
	}
	right := chip.Background(indigo).Render(who)
	if l := m.sh.live; l != nil {
		right = chip.Background(purple).Render("♪ "+l.room.Channel) + right
	}

	on := lipgloss.NewStyle().Background(barBg)
	var hints []string
	for _, k := range m.keys() {
		hints = append(hints, keyStyle.Background(barBg).Render(k[0])+on.Foreground(muted).Render(" "+k[1]))
	}
	room := m.width - lipgloss.Width(left) - lipgloss.Width(right)
	mid := strings.Join(hints, on.Foreground(faint).Render(" • "))
	for lipgloss.Width(mid)+2 > room && len(hints) > 1 { // drop hints that do not fit
		hints = hints[:len(hints)-1]
		mid = strings.Join(hints, on.Foreground(faint).Render(" • "))
	}
	pad := max(room-lipgloss.Width(mid)-1, 0)
	return left + on.Render(" ") + mid + on.Render(strings.Repeat(" ", pad)) + right
}

// houseView shows which house a new room starts in, if any.
func (m model) houseView() string {
	switch {
	case m.loadingHouses:
		return m.spinner.View() + dim.Render(" Loading your houses…")
	case m.house == 0 || m.house > len(m.houses):
		if m.housesLoaded && len(m.houses) == 0 {
			return badge("none", fuchsia) + dim.Render("  You are in no house you can start a room in.")
		}
		return badge("none", fuchsia) + dim.Render(fmt.Sprintf("  ↑ ↓ picks one of your %d houses.", len(m.houses)))
	}
	h := m.houses[m.house-1]
	return badge(clip(h.Name, 40), fuchsia) + dim.Render(fmt.Sprintf("  %d members · %d of %d", h.NumMembers, m.house, len(m.houses)))
}
