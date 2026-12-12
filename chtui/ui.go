package main

import (
	"fmt"
	"net/url"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
)

type screen int

const (
	scrBusy     screen = iota // waiting on the network; m.busy says for what
	scrSignIn                 // choose how to sign in
	scrPhone                  // type phone number
	scrCode                   // type SMS code
	scrRooms                  // Rooms tab: the feed
	scrRoomCode               // type a room code or link
	scrNewRoom                // type a topic for a new room
	scrPeek                   // preview a room before joining
	scrFriends                // Friends tab
	scrLive                   // Room tab: the room we are in
	scrGif                    // type a Giphy link or id to show in the room
	scrAide                   // type a request for Aide to answer aloud
)

// Tabs across the top. The Room tab exists only while in a room.
const (
	tabRooms = iota
	tabFriends
	tabRoom
)

// Ways to enter a room.
const (
	enterNone   = iota
	enterStage  // join ready to speak; never asks for the stage
	enterListen // join in the audience
	enterCreate // start a new room, on air
)

var privacyLevels = []string{"friend", "friend_of_friend", "social", "public"}

// live is the room we are in. Its audio connection runs the whole time: as a
// listener it hears the room and learns who is talking; on stage it also publishes.
type live struct {
	visitStarted  time.Time
	room          *Room
	stream        *Stream
	onStage       bool
	state         string
	joined        bool // connected to the room's audio
	muted         bool
	listen        bool // the room is played out loud
	held          bool // the input is disconnected, so silence is going out until it is back
	level         int  // our own input level, 0-100
	localSpeaking bool // the SDK's local speech VAD, excluding mixer volume
	stats         AudioEvent
	users         []RoomUser
	usersLoading  bool // serialize roster requests so older answers cannot create false joins
	greetings     greetingState
	aide          aideState
	saved         roomHistory // this room's kept transcript, shown while Aide is off
	log           []string

	levels map[int64]int  // who is talking right now, and how loudly (0-100)
	quiet  map[int64]bool // speakers who have muted themselves

	selected int64     // the speaker picked with the arrow keys, by user id; 0 for none
	confirm  *RoomUser // the speaker we are asking to confirm as moderator

	gif      string // GIF being shown or looped, by Giphy id; empty for none
	gifLoop  bool   // send it again each time it expires
	gifShown bool   // the first send went through
	gifGen   int    // bumped on every change, so answers about an older GIF are dropped

	invited map[int64]bool // friends we invited to this room

	handUp     bool
	token      string // the audio token the connection was made with
	restarts   int    // times the audio helper was restarted after stopping by itself
	fatal      bool   // the audio helper gave up; do not restart it
	promoting  bool   // the audio connection is being replaced: going on stage, or restarting
	wasInvited bool   // last poll showed us invited or on stage, so an invitation is announced only once
	offStage   int    // consecutive polls that showed us off stage while streaming
}

// shared outlives the model, so main can clean up if the program is killed mid-stream.
type shared struct {
	live *live
}

type model struct {
	client   *Client
	audio    Audio
	sh       *shared
	av       *avatarStore
	clubdeck *Session // Clubdeck's saved login, if there is one
	account  string   // the named account this run uses, if any
	greeter  *openAIGreeter

	screen screen
	prev   screen // screen to return to from scrBusy
	busy   string
	err    string
	note   string
	width  int
	height int

	spinner  spinner.Model
	frame    int // animation clock, advanced by the spinner
	showHelp bool
	help     viewport.Model

	showInfo  bool // the details view is open
	info      viewport.Model
	infoTitle string

	input         textinput.Model
	cursor        int
	scroll        int // first visible row of the people in the room
	phone         string
	privacy       int
	houses        []House // where a new room can be started; loaded when the new-room screen opens
	housesLoaded  bool
	loadingHouses bool
	house         int // index into houses plus one; 0 starts the room outside any house

	rooms       []Room
	feedNext    string // cursor for the next page of rooms; empty when there are no more
	feedGen     int    // bumped on every reload, so a late page from an older feed is dropped
	loadingMore bool

	friends        []Friend
	friendsLoaded  bool
	loadingFriends bool
	fcursor        int

	// Friend requests, shown on the Friends tab in place of the friends with f.
	showRequests    bool
	requests        []Friend
	requestsLoaded  bool
	loadingRequests bool
	rcursor         int
	answering       map[int64]bool // requests being accepted or declined right now

	peek       Room   // room being previewed
	peekFrom   screen // where the preview was opened from
	peekFriend string // friend we followed into the preview, if any
	newTopic   string

	device     Device   // input to stream; Name is empty until one is picked
	picking    bool     // the input picker is open
	devices    []Device // nil while the picker is still loading
	outputs    []Device
	output     string // device the room plays on, by name; empty for the Mac's default
	pickTab    int    // which list the picker shows: pickInput or pickOutput
	outCursor  int
	pickCursor int
	pend       int // enter* to run once an input is picked
	entering   int // enter* now in progress, or the last one run
	connecting bool
	leaving    bool
	quitAfter  bool
	gifLoop    bool // the GIF prompt is set to loop rather than play once
	asking     bool // the "end the room or just leave?" prompt is open
	askQuit    bool // quit once the prompt is answered
}

// ---------- messages ----------

type (
	sessionMsg  struct{ err error }
	codeSentMsg struct{ err error }
	signedInMsg struct {
		sess *Session
		err  error
	}
	feedMsg struct {
		rooms []Room
		next  string
		err   error
	}
	moreRoomsMsg struct {
		gen   int
		rooms []Room
		next  string
		err   error
	}
	friendsMsg struct {
		friends []Friend
		err     error
	}
	requestsMsg struct {
		requests []Friend
		err      error
	}
	answerMsg struct {
		uid    int64
		name   string
		accept bool
		err    error
	}
	housesMsg struct {
		houses []House
		err    error
	}
	devicesMsg struct {
		devices []Device
		outputs []Device
		err     error
	}
	inviteMsg struct {
		l     *live
		uid   int64
		name  string
		stage bool // an invitation up to the stage, rather than to the room
		err   error
	}
	// needDeviceMsg: the remembered input is not connected, so nothing was joined.
	needDeviceMsg struct{ devices, outputs []Device }
	liveMsg       struct {
		live    *live
		err     error
		leftOld bool // the room we were in before has been left
	}
	stageMsg struct {
		l      *live
		stream *Stream
		token  string
		err    error
		dead   bool // the old audio connection is gone and no new one came up
	}
	restartMsg struct {
		l      *live
		stream *Stream
		err    error
	}
	handMsg struct {
		l   *live
		up  bool
		err error
	}
	modMsg struct {
		l    *live
		user RoomUser
		err  error
	}
	audioMsg struct {
		stream *Stream
		ev     AudioEvent
	}
	audioEndedMsg struct{ stream *Stream }
	pingTickMsg   struct{ l *live }
	pollTickMsg   struct{ l *live }
	pingMsg       struct {
		l           *live
		shouldLeave bool
		err         error
	}
	usersMsg struct {
		l         *live
		users     []RoomUser
		err       error
		creatorID int64
	}
	leftMsg struct{ note string }
)

// ---------- commands ----------

func (m model) checkSession() tea.Cmd {
	c := m.client
	return func() tea.Msg { return sessionMsg{c.Me()} }
}

func (m model) loadFeed() tea.Cmd {
	c := m.client
	return func() tea.Msg {
		rooms, next, err := c.Feed("")
		return feedMsg{rooms, next, err}
	}
}

// loadMore fetches the next page of the feed, if there is one and it is not already on its way.
func (m *model) loadMore() tea.Cmd {
	if m.feedNext == "" || m.loadingMore {
		return nil
	}
	m.loadingMore = true
	c, gen, cursor := m.client, m.feedGen, m.feedNext
	return func() tea.Msg {
		rooms, next, err := c.Feed(cursor)
		return moreRoomsMsg{gen, rooms, next, err}
	}
}

func (m *model) loadFriends() tea.Cmd {
	if m.loadingFriends {
		return nil
	}
	m.loadingFriends = true
	c := m.client
	return func() tea.Msg {
		friends, err := c.Friends()
		return friendsMsg{friends, err}
	}
}

func (m *model) loadRequests() tea.Cmd {
	if m.loadingRequests {
		return nil
	}
	m.loadingRequests = true
	c := m.client
	return func() tea.Msg {
		requests, err := c.FriendRequests()
		return requestsMsg{requests, err}
	}
}

// answerRequest accepts or declines a friend request.
func (m *model) answerRequest(f Friend, accept bool) tea.Cmd {
	if m.answering[f.UserID] {
		return nil
	}
	if m.answering == nil {
		m.answering = map[int64]bool{}
	}
	m.answering[f.UserID] = true
	c := m.client
	return func() tea.Msg {
		return answerMsg{uid: f.UserID, name: f.Name, accept: accept, err: c.AnswerFriendRequest(f, accept)}
	}
}

func (m model) loadDevices() tea.Cmd {
	a := m.audio
	return func() tea.Msg {
		devices, outputs, err := a.ListDevices()
		return devicesMsg{devices, outputs, err}
	}
}

func hasDevice(devices []Device, name string) bool {
	return slices.ContainsFunc(devices, func(d Device) bool { return d.Name == name })
}

// enterCmd leaves the room we are in (if any), joins or creates the new one,
// and connects to its audio: publishing when on stage, listening otherwise.
func (m model) enterCmd(kind int) tea.Cmd {
	c, a, dev, old := m.client, m.audio, m.device, m.sh.live
	channel, topic, privacy := m.peek.Channel, m.newTopic, privacyLevels[m.privacy]
	var house int64
	if m.house > 0 && m.house <= len(m.houses) {
		house = m.houses[m.house-1].ID
	}
	return func() tea.Msg {
		if kind != enterListen { // check the input before touching any room
			devices, outputs, err := a.ListDevices()
			if err != nil {
				return liveMsg{err: err}
			}
			if !hasDevice(devices, dev.Name) {
				return needDeviceMsg{devices, outputs}
			}
		}
		if old != nil {
			closeLive(c, old, false) // moving to another room never ends the one we leave
		}
		var room *Room
		var err error
		onStage := true
		if kind == enterCreate {
			room, err = c.Create(topic, privacy, house)
		} else {
			room, onStage, err = c.Join(channel, kind == enterStage)
		}
		if err != nil {
			return liveMsg{err: err, leftOld: old != nil}
		}
		l := &live{visitStarted: time.Now(), room: room, token: room.Token, onStage: onStage, wasInvited: onStage, state: "connecting", listen: true, users: room.Users,
			levels: map[int64]int{}, quiet: map[int64]bool{}, invited: map[int64]bool{}}
		if room.Token == "" {
			closeRoom(c, room, room.Created)
			return liveMsg{err: fmt.Errorf("Clubhouse returned no audio token for room %s", room.Channel), leftOld: old != nil}
		}
		l.stream, err = a.Start(room.Channel, room.Token, c.sess.UserID, onStage, dev.Name, true, false)
		if err != nil {
			closeRoom(c, room, room.Created) // a room we just started and cannot use is ended
			return liveMsg{err: err, leftOld: old != nil}
		}
		return liveMsg{live: l, leftOld: old != nil}
	}
}

// goOnStage moves us from the audience to the stage: it gets a publishing
// token, then swaps the listening connection for a publishing one.
func (m model) goOnStage() tea.Cmd {
	c, a, l, dev := m.client, m.audio, m.sh.live, m.device
	old, listen := l.stream, l.listen
	return func() tea.Msg {
		devices, _, err := a.ListDevices()
		if err != nil {
			return stageMsg{l: l, err: err}
		}
		if !hasDevice(devices, dev.Name) {
			return stageMsg{l: l, err: fmt.Errorf("the input %q is not connected; press d to pick another", dev.Name)}
		}
		token, err := c.BecomeSpeaker(l.room.Channel)
		if err != nil {
			return stageMsg{l: l, err: err}
		}
		old.Stop()
		stream, err := a.Start(l.room.Channel, token, c.sess.UserID, true, dev.Name, listen, false)
		return stageMsg{l: l, stream: stream, token: token, err: err, dead: err != nil}
	}
}

// restartAudio brings the audio helper back after it stopped by itself, with
// the same token and in the same state.
func (m model) restartAudio() tea.Cmd {
	a, l, uid, dev := m.audio, m.sh.live, m.client.sess.UserID, m.device
	channel, token, onStage, listen, muted := l.room.Channel, l.token, l.onStage, l.listen, l.muted
	return func() tea.Msg {
		time.Sleep(time.Second)
		stream, err := a.Start(channel, token, uid, onStage, dev.Name, listen, muted)
		return restartMsg{l, stream, err}
	}
}

func (m model) raiseHand(up bool) tea.Cmd {
	c, l := m.client, m.sh.live
	return func() tea.Msg { return handMsg{l, up, c.RaiseHand(l.room.Channel, up)} }
}

// loadHouses fetches the houses a room can be started in, once per session.
func (m *model) loadHouses() tea.Cmd {
	if m.housesLoaded || m.loadingHouses {
		return nil
	}
	m.loadingHouses = true
	c := m.client
	return func() tea.Msg {
		houses, err := c.Houses()
		return housesMsg{houses, err}
	}
}

// invite asks a friend to come to the room we are in.
func (m model) invite(f Friend) tea.Cmd {
	c, l := m.client, m.sh.live
	return func() tea.Msg {
		return inviteMsg{l: l, uid: f.UserID, name: f.Name, err: c.Invite(l.room.Channel, f.UserID)}
	}
}

// inviteToStage invites someone in the audience up to the stage.
func (m model) inviteToStage(u RoomUser) tea.Cmd {
	c, l := m.client, m.sh.live
	return func() tea.Msg {
		return inviteMsg{l: l, uid: u.UserID, name: u.Name, stage: true, err: c.InviteSpeaker(l.room.Channel, u.UserID)}
	}
}

// canInviteUp reports whether we may invite u to the stage: we moderate the
// room, and u is someone else in the audience who has not been invited yet.
func (m model) canInviteUp(u RoomUser) bool {
	return m.canEnd() && !u.IsSpeaker && !u.IsInvitedAsSpeaker && u.UserID != m.client.sess.UserID
}

func (m model) makeModerator(u RoomUser) tea.Cmd {
	c, l := m.client, m.sh.live
	return func() tea.Msg { return modMsg{l, u, c.MakeModerator(l.room.Channel, u.UserID)} }
}

// stage lists the people on stage, in the order they are drawn.
func (l *live) stage() []RoomUser {
	var out []RoomUser
	for _, u := range l.users {
		if u.IsSpeaker {
			out = append(out, u)
		}
	}
	return out
}

// people lists everyone in the room in the order they are drawn: stage, then audience.
func (l *live) people() []RoomUser {
	out := l.stage()
	for _, u := range l.users {
		if !u.IsSpeaker {
			out = append(out, u)
		}
	}
	return out
}

// picked returns the person selected with the arrow keys, if any.
func (l *live) picked() (RoomUser, bool) {
	for _, u := range l.users {
		if u.UserID == l.selected && l.selected != 0 {
			return u, true
		}
	}
	return RoomUser{}, false
}

// selectPerson moves the selection through the room by step and scrolls it into view.
func (m *model) selectPerson(step int) {
	l := m.sh.live
	people := l.people()
	if len(people) == 0 {
		l.selected = 0
		return
	}
	idx := -1
	for i, u := range people {
		if u.UserID == l.selected {
			idx = i
		}
	}
	switch {
	case idx < 0 && step > 0:
		idx = 0
	case idx < 0:
		idx = len(people) - 1
	default:
		idx = min(max(idx+step, 0), len(people)-1)
	}
	l.selected = people[idx].UserID

	// Where the person is drawn, in lines from the top of the people area.
	// The stage: a heading, then rows of tiles. The audience: a blank line,
	// a heading, then rows of cells two lines tall with a gap between rows.
	onStage := len(l.stage())
	top, height := 1+idx/m.tilesPerRow()*tileRows, tileRows
	if idx >= onStage {
		stageLines := 1 + (onStage+m.tilesPerRow()-1)/m.tilesPerRow()*tileRows
		if onStage == 0 {
			stageLines = 2
		}
		top, height = stageLines+2+(idx-onStage)/m.cellsPerRow()*3, 2
	}
	if visible := m.roomRows() - 1; top+height > m.scroll+visible {
		m.scroll = top + height - visible
	}
	m.scroll = min(max(min(m.scroll, top-1), 0), m.roomScrollMax())
}

// infoFor opens the details of whatever the cursor is on: a person if one is
// picked or listed, otherwise the room.
func (m *model) infoFor() {
	roomInfo := func(r Room) {
		if len(r.Raw) == 0 {
			m.note = "There are no details for this room until you join it."
			return
		}
		m.openInfo("Room "+r.Channel+" · "+r.Title(), r.Raw, "users", "success")
	}
	switch m.screen {
	case scrRooms:
		if len(m.rooms) > 0 {
			roomInfo(m.rooms[m.cursor])
		}
	case scrPeek:
		roomInfo(m.peek)
	case scrFriends:
		if m.showRequests {
			if len(m.requests) > 0 {
				f := m.requests[m.rcursor]
				m.openInfo("Friend request · "+f.Name, f.Raw)
			}
			return
		}
		if len(m.friends) > 0 {
			f := m.friends[m.fcursor]
			m.openInfo("Friend · "+f.Name, f.Raw)
		}
	case scrLive:
		l := m.sh.live
		if u, ok := l.picked(); ok {
			m.openInfo("Person · "+u.Name, u.Raw)
			return
		}
		roomInfo(*l.room)
	}
}

// closeRoom leaves a room. With end it first tries to end the room for everyone,
// and falls back to just leaving if Clubhouse refuses.
func closeRoom(c *Client, room *Room, end bool) string {
	refused := ""
	if end {
		err := c.End(room.Channel)
		if err == nil {
			return "Ended room " + room.Channel + "."
		}
		refused = " Could not end it: " + err.Error()
	}
	if err := c.Leave(room.Channel); err != nil {
		return "Could not leave room " + room.Channel + ": " + err.Error()
	}
	return "Left room " + room.Channel + "." + refused
}

// closeLive disconnects the audio and leaves (or ends) the room.
func closeLive(c *Client, l *live, end bool) string {
	if s := l.aide.session; s != nil {
		s.cancel()
	}
	if job := l.greetings.job; job != nil {
		job.cancel()
	}
	if l.stream != nil {
		l.stream.Stop()
	}
	return closeRoom(c, l.room, end)
}

// canEnd reports whether we may end the room for everyone: we started it, or we moderate it.
func (m model) canEnd() bool {
	l := m.sh.live
	if l == nil {
		return false
	}
	for _, u := range l.users {
		if u.UserID == m.client.sess.UserID && u.IsModerator {
			return true
		}
	}
	return l.room.Created
}

// canPromote reports whether we may make u a moderator: we moderate the room,
// and u is someone else on stage who is not a moderator yet.
func (m model) canPromote(u RoomUser) bool {
	return m.canEnd() && u.IsSpeaker && !u.IsModerator && u.UserID != m.client.sess.UserID
}

// askLeave is how the user leaves a room. If they may end it, they are asked
// whether to end it for everyone or just leave; otherwise they simply leave.
func (m *model) askLeave(quit bool) tea.Cmd {
	if !m.canEnd() {
		m.quitAfter = m.quitAfter || quit
		return m.leave(false)
	}
	m.asking, m.askQuit, m.picking, m.showHelp, m.showInfo = true, quit, false, false, false
	return nil
}

// leave starts leaving the current room; leftMsg arrives when it is done.
func (m *model) leave(end bool) tea.Cmd {
	c, l := m.client, m.sh.live
	m.haltGreeting(false)
	m.stopAide()
	m.leaving, m.picking, m.showHelp, m.showInfo, m.asking = true, false, false, false, false
	what := "Leaving the room…"
	if end {
		what = "Ending the room…"
	}
	return m.wait(what, func() tea.Msg { return leftMsg{closeLive(c, l, end)} })
}

func waitAudio(s *Stream) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-s.Events
		if !ok {
			return audioEndedMsg{s}
		}
		return audioMsg{s, ev}
	}
}

func pingTick(l *live) tea.Cmd {
	return tea.Tick(30*time.Second, func(time.Time) tea.Msg { return pingTickMsg{l} })
}

func pollTick(l *live) tea.Cmd {
	return tea.Tick(10*time.Second, func(time.Time) tea.Msg { return pollTickMsg{l} })
}

func (m model) ping() tea.Cmd {
	c, l := m.client, m.sh.live
	return func() tea.Msg {
		shouldLeave, err := c.Ping(l.room.Channel)
		return pingMsg{l, shouldLeave, err}
	}
}

func (m *model) loadUsers() tea.Cmd {
	c, l := m.client, m.sh.live
	if l.usersLoading {
		return nil
	}
	l.usersLoading = true
	return func() tea.Msg {
		room, err := c.Channel(l.room.Channel)
		return usersMsg{l: l, users: room.Users, err: err, creatorID: room.CreatorID}
	}
}

// wantPhotos queues the profile photos of users, up to a sensible number.
func (m model) wantPhotos(users []RoomUser) tea.Cmd {
	urls := make([]string, 0, len(users))
	for i, u := range users {
		if i == 200 {
			break
		}
		urls = append(urls, u.PhotoURL)
	}
	return m.av.want(urls...)
}

// ---------- model ----------

func newModel(client *Client, audio Audio, sh *shared) model {
	m := model{client: client, audio: audio, sh: sh, av: newAvatarStore(), clubdeck: loadClubdeckSession(), screen: scrSignIn,
		input: newInput(), spinner: newSpinner(), help: viewport.New(), info: viewport.New(), width: 80, height: 24}
	m.greeter = newOpenAIGreeter()
	pref := loadDevicePref()
	m.device, m.output, m.audio.output = Device{Name: pref.Name}, pref.Output, pref.Output
	if client.sess != nil {
		m.screen, m.busy = scrBusy, "Checking saved login…"
	}
	m.layoutHelp()
	return m
}

func (m model) Init() tea.Cmd {
	if m.client.sess != nil {
		return tea.Batch(m.spinner.Tick, m.checkSession())
	}
	return m.spinner.Tick
}

func (m *model) ask(s screen, placeholder string) tea.Cmd {
	m.screen = s
	m.input.Reset()
	m.input.Placeholder = placeholder
	return m.input.Focus()
}

func (m *model) wait(what string, cmd tea.Cmd) tea.Cmd {
	if m.screen != scrBusy {
		m.prev = m.screen
	}
	m.screen, m.busy = scrBusy, what
	return cmd
}

func (m *model) fail(s screen, err error) {
	m.screen, m.err = s, err.Error()
}

// inRoom reports whether l, carried by a message, is still the room we are in.
func (m model) inRoom(l *live) bool {
	return l != nil && m.sh.live == l && !m.leaving && !m.connecting
}

// tab reports which tab the current screen belongs to.
func (m model) tab() int {
	s := m.screen
	if s == scrBusy {
		s = m.prev
	}
	if s == scrPeek {
		s = m.peekFrom
	}
	switch s {
	case scrFriends:
		return tabFriends
	case scrLive, scrGif, scrAide:
		return tabRoom
	}
	return tabRooms
}

// setTab switches tabs. Friends and friend requests reload each time the tab is opened.
func (m *model) setTab(t int) tea.Cmd {
	switch {
	case t == tabFriends:
		m.screen = scrFriends
		return tea.Batch(m.loadFriends(), m.loadRequests())
	case t == tabRoom && m.sh.live != nil:
		m.screen = scrLive
	default:
		m.screen = scrRooms
	}
	return nil
}

// openPeek shows the preview of a room, using the feed's data for it if we have any.
func (m *model) openPeek(room Room, friend string) tea.Cmd {
	for _, r := range m.rooms {
		if r.Channel == room.Channel {
			room = r
		}
	}
	m.peekFrom, m.peekFriend = m.screen, friend
	if m.screen == scrRoomCode {
		m.peekFrom = scrRooms
	}
	m.peek, m.screen = room, scrPeek
	return m.wantPhotos(room.Users)
}

// openPicker shows the input picker and loads the device list behind it.
func (m *model) openPicker() tea.Cmd {
	m.picking, m.devices, m.outputs, m.pickCursor, m.outCursor, m.pickTab = true, nil, nil, 0, 0, pickInput
	return m.loadDevices()
}

// enter starts joining or creating a room, asking for an input first if none is chosen.
func (m *model) enter(kind int) tea.Cmd {
	if l := m.sh.live; l != nil && kind != enterCreate && l.room.Channel == m.peek.Channel {
		m.screen = scrLive // already in this room
		return nil
	}
	if kind != enterListen && m.device.Name == "" {
		m.pend = kind
		return m.openPicker()
	}
	what := "Joining room " + m.peek.Channel + "…"
	if kind == enterCreate {
		what = "Starting the room…"
	}
	cmd := m.wait(what, m.enterCmd(kind))
	m.haltGreeting(false)
	m.stopAide()
	m.pend, m.entering, m.connecting = enterNone, kind, true
	return cmd
}

func (m model) signInChoices() []string {
	var out []string
	if m.clubdeck != nil {
		name := m.clubdeck.Name
		if name == "" {
			name = fmt.Sprint("user ", m.clubdeck.UserID)
		}
		out = append(out, "Use Clubdeck's saved login ("+name+")")
	}
	return append(out, "Sign in with a phone number")
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m.logInput(msg)
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layoutHelp()
		if m.showInfo && m.infoTitle == "AI voice reply · sources" {
			m.openAideReply()
		}
		m.refreshAideMemory()
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		m.frame++
		return m, cmd

	case tea.KeyPressMsg:
		return m.key(msg)

	case avatarMsg:
		return m, m.av.done(msg)

	case sessionMsg:
		if msg.err != nil {
			m.client.sess = nil
			m.fail(scrSignIn, fmt.Errorf("saved login did not work: %w", msg.err))
			return m, nil
		}
		if err := m.client.sess.save(); err != nil {
			m.err = "could not save the login: " + err.Error()
		}
		m.prev = scrRooms
		return m, m.wait("Loading rooms…", m.loadFeed())

	case codeSentMsg:
		if msg.err != nil {
			m.fail(scrPhone, msg.err)
			return m, m.input.Focus()
		}
		return m, m.ask(scrCode, "1234")

	case signedInMsg:
		if msg.err != nil {
			m.fail(scrCode, msg.err)
			m.input.Reset()
			return m, m.input.Focus()
		}
		m.client.sess = msg.sess
		if err := msg.sess.save(); err != nil {
			m.err = "signed in, but could not save the login: " + err.Error()
		} else if m.account != "" {
			m.note = fmt.Sprintf("Signed in. This login is saved as the account %q.", m.account)
			if other := sameAccountAs(m.account, msg.sess.UserID); other != "" {
				m.note += fmt.Sprintf(" It is the same Clubhouse account as %q.", other)
			}
		}
		m.prev = scrRooms
		return m, m.wait("Loading rooms…", m.loadFeed())

	case feedMsg:
		if msg.err != nil {
			m.err = msg.err.Error()
		} else {
			m.rooms, m.feedNext = msg.rooms, msg.next
			m.feedGen++
			m.loadingMore = false
		}
		if m.prev == scrPeek { // a refresh from the preview: stay there
			m.screen = scrPeek
			if msg.err == nil {
				found := false
				for _, r := range m.rooms {
					if r.Channel == m.peek.Channel {
						m.peek, found = r, true
					}
				}
				switch {
				case found:
				case m.peek.NumAll > 0 || len(m.peek.Users) > 0: // it came from a later page
					m.note = "This room is not at the top of your feed any more, so the preview was not refreshed."
				default:
					m.note = "This room is not on your feed right now, so there is no preview."
				}
			}
			return m, m.wantPhotos(m.peek.Users)
		}
		m.screen, m.cursor = scrRooms, 0
		return m, nil

	case moreRoomsMsg:
		if msg.gen != m.feedGen {
			return m, nil
		}
		m.loadingMore = false
		if msg.err != nil {
			m.err = "Could not load more rooms: " + msg.err.Error()
			return m, nil
		}
		m.feedNext = msg.next
		have := map[string]bool{}
		for _, r := range m.rooms {
			have[r.Channel] = true
		}
		for _, r := range msg.rooms { // rooms move around between pages
			if !have[r.Channel] {
				m.rooms = append(m.rooms, r)
			}
		}
		return m, nil

	case housesMsg:
		m.loadingHouses = false
		if msg.err != nil {
			m.err = "Could not load your houses: " + msg.err.Error()
			return m, nil
		}
		m.houses, m.housesLoaded = msg.houses, true
		if m.house > len(m.houses) {
			m.house = 0
		}
		return m, nil

	case friendsMsg:
		m.loadingFriends = false
		if msg.err != nil {
			m.err = "Could not load friends: " + msg.err.Error()
			return m, nil
		}
		// In a room first, then online, then the rest; Clubhouse's order within each.
		rank := func(f Friend) int {
			switch {
			case f.Room() != "":
				return 0
			case f.Online:
				return 1
			}
			return 2
		}
		sort.SliceStable(msg.friends, func(i, j int) bool { return rank(msg.friends[i]) < rank(msg.friends[j]) })
		m.friends, m.friendsLoaded = msg.friends, true
		m.fcursor = min(m.fcursor, max(len(m.friends)-1, 0))
		urls := make([]string, len(m.friends))
		for i, f := range m.friends {
			urls[i] = f.PhotoURL
		}
		return m, m.av.want(urls...)

	case requestsMsg:
		m.loadingRequests = false
		if msg.err != nil {
			m.err = "Could not load friend requests: " + msg.err.Error()
			return m, nil
		}
		m.requests, m.requestsLoaded = msg.requests, true
		m.rcursor = min(m.rcursor, max(len(m.requests)-1, 0))
		urls := make([]string, len(m.requests))
		for i, f := range m.requests {
			urls[i] = f.PhotoURL
		}
		return m, m.av.want(urls...)

	case answerMsg:
		delete(m.answering, msg.uid)
		name := clean(msg.name)
		if msg.err != nil {
			verb := "decline"
			if msg.accept {
				verb = "accept"
			}
			m.err = fmt.Sprintf("Could not %s %s: %v", verb, name, msg.err)
			return m, nil
		}
		for i, f := range m.requests {
			if f.UserID == msg.uid {
				m.requests = append(m.requests[:i:i], m.requests[i+1:]...)
				break
			}
		}
		m.rcursor = min(m.rcursor, max(len(m.requests)-1, 0))
		if !msg.accept {
			m.note = "Declined " + name + "'s friend request."
			return m, nil
		}
		m.note = "You and " + name + " are now friends."
		return m, m.loadFriends()

	case devicesMsg:
		if !m.picking {
			return m, nil
		}
		if msg.err != nil {
			m.picking, m.pend, m.err = false, enterNone, msg.err.Error()
			return m, nil
		}
		m.devices, m.outputs = msg.devices, msg.outputs
		for i, d := range m.devices {
			if d.Name == m.device.Name {
				m.pickCursor = i
			}
		}
		for i, d := range m.outputs {
			if d.Name == m.output {
				m.outCursor = i
			}
		}
		return m, nil

	case inviteMsg:
		if !m.inRoom(msg.l) {
			return m, nil
		}
		name := clean(msg.name)
		switch {
		case msg.err != nil:
			m.err = fmt.Sprintf("Could not invite %s: %v", name, msg.err)
		case msg.stage:
			m.logf("Invited %s to the stage.", name)
			return m, m.loadUsers()
		default:
			msg.l.invited[msg.uid] = true
			m.note = fmt.Sprintf("Invited %s to %s.", name, clean(msg.l.room.Title()))
			m.logf("Invited %s to the room.", name)
		}
		return m, nil

	case needDeviceMsg:
		m.connecting, m.screen = false, m.prev
		if m.quitAfter {
			return m, tea.Quit
		}
		m.err = fmt.Sprintf("%q is not connected. Pick another input.", m.device.Name)
		m.pend, m.picking, m.devices, m.outputs, m.pickCursor, m.pickTab = m.entering, true, msg.devices, msg.outputs, 0, pickInput
		if m.screen == scrNewRoom {
			return m, m.input.Focus()
		}
		return m, nil

	case liveMsg:
		m.connecting = false
		if msg.leftOld {
			m.sh.live = nil
		}
		if msg.err != nil {
			if m.quitAfter {
				return m, tea.Quit
			}
			m.fail(m.prev, msg.err)
			if m.prev == scrLive {
				m.screen = scrRooms
			}
			if msg.leftOld {
				m.err += " You have left the room you were in."
			}
			if m.prev == scrNewRoom {
				return m, m.input.Focus()
			}
			return m, nil
		}
		l := msg.live
		m.sh.live, m.screen, m.scroll = l, scrLive, 0
		m.logf("Entered room %s.", l.room.Channel)
		if m.quitAfter { // Ctrl-C arrived while joining
			return m, m.leave(m.sh.live.room.Created)
		}
		if !l.onStage && m.entering == enterStage {
			m.logf("You are in the audience. Press s to go on stage, or h to raise your hand.")
		}
		return m, tea.Batch(pingTick(l), pollTick(l), m.loadUsers(), waitAudio(l.stream), m.wantPhotos(l.users))

	case stageMsg:
		l := msg.l
		if l == nil || m.sh.live != l || m.leaving {
			if msg.stream != nil { // we left while this was starting
				go msg.stream.Stop()
			}
			return m, nil
		}
		l.promoting = false
		if msg.dead {
			m.err = "Lost the room's audio while going on stage: " + msg.err.Error()
			return m, m.leave(m.sh.live.room.Created)
		}
		if msg.err != nil {
			m.logf("Could not go on stage: %v", msg.err)
			return m, nil
		}
		l.stream, l.token, l.onStage, l.joined, l.state, l.held = msg.stream, msg.token, true, false, "connecting", false
		l.handUp, l.offStage, l.wasInvited = false, 0, true
		m.logf("You are on stage.")
		return m, tea.Batch(waitAudio(l.stream), m.loadUsers())

	case handMsg:
		if !m.inRoom(msg.l) {
			return m, nil
		}
		if msg.err != nil {
			m.logf("Could not change your hand: %v", msg.err)
			return m, nil
		}
		msg.l.handUp = msg.up
		m.logf("%s", map[bool]string{true: "Hand raised.", false: "Hand lowered."}[msg.up])
		return m, nil

	case modMsg:
		if !m.inRoom(msg.l) {
			return m, nil
		}
		if msg.err != nil {
			m.err = fmt.Sprintf("Could not make %s a moderator: %v", clean(msg.user.Name), msg.err)
			return m, nil
		}
		for i := range msg.l.users {
			if msg.l.users[i].UserID == msg.user.UserID {
				msg.l.users[i].IsModerator = true
			}
		}
		m.logf("Made %s a moderator.", msg.user.Name)
		return m, m.loadUsers()

	case audioMsg:
		l := m.sh.live
		if l == nil || l.stream != msg.stream {
			return m, nil // a connection we have already replaced or closed
		}
		if m.leaving || m.connecting {
			return m, waitAudio(msg.stream)
		}
		return m, tea.Batch(m.audioEvent(msg.ev), waitAudio(msg.stream))

	case audioEndedMsg:
		l := m.sh.live
		if l == nil || l.stream != msg.stream || m.leaving || m.connecting || l.promoting {
			return m, nil // expected: we closed it ourselves
		}
		m.haltGreeting(true)
		if !l.fatal && l.restarts < 3 {
			l.restarts++
			l.promoting, l.joined, l.state, l.level = true, false, "connecting", 0
			clear(l.levels)
			m.logf("The audio helper stopped. Restarting it (try %d of 3)…", l.restarts)
			return m, m.restartAudio()
		}
		if m.err == "" {
			m.err = "The audio helper stopped unexpectedly."
		}
		return m, m.leave(m.sh.live.room.Created)

	case restartMsg:
		l := msg.l
		if m.sh.live != l || m.leaving {
			if msg.stream != nil { // we left while it was starting
				go msg.stream.Stop()
			}
			return m, nil
		}
		l.promoting = false
		if msg.err != nil {
			m.err = "Lost the room's audio: " + msg.err.Error()
			return m, m.leave(l.room.Created)
		}
		l.stream, l.held = msg.stream, false
		if !l.onStage { // moved to the audience while it was restarting
			l.stream.ToAudience()
		}
		return m, waitAudio(l.stream)

	case pingTickMsg:
		if m.sh.live != msg.l {
			return m, nil
		}
		if !m.inRoom(msg.l) {
			return m, pingTick(msg.l)
		}
		return m, tea.Batch(m.ping(), pingTick(msg.l))

	case pollTickMsg:
		if m.sh.live != msg.l {
			return m, nil
		}
		if !m.inRoom(msg.l) {
			return m, pollTick(msg.l)
		}
		return m, tea.Batch(m.loadUsers(), pollTick(msg.l))

	case pingMsg:
		if !m.inRoom(msg.l) {
			return m, nil
		}
		if msg.err != nil {
			m.logf("Keep-alive failed: %v", msg.err)
		} else if msg.shouldLeave {
			m.err = "Clubhouse says the room is over."
			return m, m.leave(m.sh.live.room.Created)
		}
		return m, nil

	case usersMsg:
		msg.l.usersLoading = false
		if !m.inRoom(msg.l) {
			return m, nil
		}
		if msg.err != nil {
			return m, nil
		}
		if msg.creatorID != 0 {
			msg.l.room.CreatorID = msg.creatorID
		}
		m.observeGreetings(msg.users)
		m.recordRoster(msg.l.users, msg.users)
		changed := m.usersChanged(msg.users)
		if job := msg.l.greetings.job; job != nil && job.request == nil && !msg.l.hasUser(job.user.UserID) {
			m.haltGreeting(false)
		}
		return m, tea.Batch(changed, m.nextGreeting(), m.wantPhotos(msg.users))

	case greetingReadyMsg:
		return m, m.greetingReady(msg)
	case greetingNextMsg:
		if !m.inRoom(msg.l) {
			return m, nil
		}
		return m, m.nextGreeting()
	case aideChatMsg:
		return m, m.aideChatReceived(msg)
	case voiceWakeTickMsg:
		return m, m.voiceWakeDue(msg)
	case voiceAddressMsg:
		return m, m.voiceAddressReceived(msg)
	case aideTickMsg:
		if m.sh.live != msg.l || msg.l.aide.session != msg.session {
			return m, nil
		}
		if !m.inRoom(msg.l) {
			return m, aideTick(msg.l, msg.session)
		}
		m.warnUnsavedTranscript()
		m.expireWaitingAide()
		return m, tea.Batch(m.loadAideChat(), m.compactAideHistory())
	case transcriptMsg:
		return m, m.transcriptReceived(msg)
	case transcriptTranslationMsg:
		return m, m.translationReceived(msg)
	case compactHistoryMsg:
		return m, m.historyCompacted(msg)

	case gifMsg:
		if !m.inRoom(msg.l) || msg.gen != msg.l.gifGen {
			return m, nil
		}
		return m, m.gifSent(msg)

	case gifTickMsg:
		if !m.inRoom(msg.l) || msg.gen != msg.l.gifGen {
			return m, nil
		}
		return m, m.gifDue()

	case leftMsg:
		m.sh.live, m.note, m.leaving = nil, msg.note, false
		if m.quitAfter {
			return m, tea.Quit
		}
		m.prev = scrRooms
		return m, m.wait("Loading rooms…", m.loadFeed())
	}

	if m.typing() {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg) // cursor blink, paste
		return m, cmd
	}
	return m, nil
}

func (m model) typing() bool {
	return m.screen == scrPhone || m.screen == scrCode || m.screen == scrRoomCode || m.screen == scrNewRoom || m.screen == scrGif || m.screen == scrAide
}

// usersChanged takes a fresh people list and reacts to our own place in it:
// invited up while in the audience, or moved off stage while streaming.
func (m *model) usersChanged(users []RoomUser) tea.Cmd {
	l := m.sh.live
	l.users = users
	var me *RoomUser
	for i := range users {
		if users[i].UserID == m.client.sess.UserID {
			me = &users[i]
		}
	}
	if me == nil {
		return nil
	}
	invited := me.IsSpeaker || me.IsInvitedAsSpeaker
	if !l.onStage {
		if invited && !l.wasInvited && !l.promoting {
			m.logf("You were invited on stage. Press s to go on air.")
		}
		if !l.promoting {
			l.wasInvited = invited
		}
		return nil
	}
	if me.IsSpeaker {
		l.offStage = 0
		return nil
	}
	if l.offStage++; l.offStage < 2 { // one stale list is not enough to drop the stream
		return nil
	}
	m.haltGreeting(false)
	m.stopAide()
	l.greetings.enabled, l.greetings.queue = false, nil
	l.stream.ToAudience()
	l.onStage, l.muted, l.held, l.level, l.offStage, l.wasInvited = false, false, false, 0, 0, false
	m.logf("You were moved to the audience. The stream stopped.")
	return nil
}

func (m *model) logf(format string, args ...any) {
	l := m.sh.live
	text := fmt.Sprintf(format, args...)
	if n := len(l.log); n > 0 && l.log[n-1][9:] == text { // the SDK repeats some errors
		return
	}
	l.log = append(l.log, time.Now().Format("15:04:05 ")+text)
	if len(l.log) > 8 {
		l.log = l.log[len(l.log)-8:]
	}
}

func (l *live) nameOf(uid int64) string {
	for _, u := range l.users {
		if u.UserID == uid {
			return u.Name
		}
	}
	return fmt.Sprint("user ", uid)
}

func (m *model) audioEvent(ev AudioEvent) tea.Cmd {
	l := m.sh.live
	switch ev.Type {
	case "state":
		l.state = ev.State
		if ev.State != "connected" {
			l.localSpeaking = false
			if s := l.aide.session; s != nil && s.contextProfile {
				m.clearAide()
			}
			m.discardVoiceChecks(l.aide.session, "connection_lost")
			m.haltGreeting(true)
			if l.aide.enabled() {
				l.aide.session.captureOn = false
				m.refreshAideMemory()
			}
		}
		if ev.State == "failed" {
			m.err = "Clubhouse's audio server refused the connection."
			return m.leave(m.sh.live.room.Created)
		}
		if ev.State != "connected" {
			m.logf("Audio connection: %s.", ev.State)
		}
	case "joined":
		l.joined = true
		if l.aide.enabled() {
			l.stream.SetTranscript(l.aide.session.id)
		}
		if l.onStage {
			m.logf("On air: streaming %q.", m.device.Name)
			l.stream.SetDevice(m.device.Name) // in case it was changed while this connection was starting
		} else {
			m.logf("Listening to the room.")
		}
	case "level":
		l.level = ev.Level
		l.localSpeaking = ev.Speaking
		return tea.Batch(m.recheckWhenSpeakerResumes(l), m.nextGreeting())
	case "speakers":
		clear(l.levels)
		for _, s := range ev.Speakers {
			l.levels[s.UID] = s.Level
		}
		return tea.Batch(m.recheckWhenSpeakerResumes(l), m.nextGreeting())
	case "user-muted":
		l.quiet[ev.UID] = ev.Muted
	case "stats":
		l.stats = ev
	case "muted":
		l.muted = ev.Muted
		if ev.Muted && l.aide.session != nil && l.aide.session.contextProfile {
			m.clearAide()
		}
		if ev.Muted {
			l.localSpeaking = false
			m.discardVoiceChecks(l.aide.session, "muted")
			m.haltGreeting(true)
		}
	case "listen":
		l.listen = ev.On
	case "device": // the input really on air, after a switch or after it came back
		l.held = ev.Name == ""
		if ev.Name == "" {
			m.discardVoiceChecks(l.aide.session, "input_unavailable")
			break
		}
		m.logf("Now streaming %q.", ev.Name)
		if ev.Name != m.device.Name { // a switch that did not happen
			m.device = Device{Name: ev.Name}
			saveDevicePref(devicePref{Name: m.device.Name, Output: m.output})
		}
	case "lost":
		if ev.Kind == "input" {
			l.held = true
			if s := l.aide.session; s != nil && s.contextProfile {
				m.clearAide()
			}
			m.discardVoiceChecks(l.aide.session, "input_unavailable")
			m.haltGreeting(true)
			m.logf("The input %q was disconnected. Sending silence until it is back; press d to pick another.", ev.Name)
		} else if l.onStage {
			m.logf("The output %q is not connected. The room is silent here so it cannot leak on air; press d to pick another.", ev.Name)
		} else {
			m.logf("The output %q is not connected, so the room plays on the Mac's default output.", ev.Name)
		}
	case "output": // the output really in use
		if ev.Name != "" {
			m.logf("The room now plays on %q.", ev.Name)
		}
		if ev.Name != m.output { // a switch that did not happen
			m.output, m.audio.output = ev.Name, ev.Name
			saveDevicePref(devicePref{Name: m.device.Name, Output: m.output})
		}
	case "user-joined", "user-left":
		delete(l.levels, ev.UID)
		delete(l.quiet, ev.UID)
		return m.loadUsers()
	case "greeting-started":
		if job := l.greetings.job; job != nil && job.id == ev.ID {
			job.waiting, job.paused = false, false
			if job.request != nil {
				now := time.Now()
				started := now
				if ev.AtMS != 0 {
					started = time.UnixMilli(ev.AtMS)
				}
				job.startedAt = started
				m.recordAideRequest(*job.request, started, aideTimingEvent{Stage: "playback_start", JobID: job.id})
				l.aide.lastReply = job.reply
				if l.aide.enabled() {
					l.aide.session.startVoicePlayback(started)
					if job.request.via == "chime" {
						l.aide.session.lastChime = started
					}
				}
				timing := aideTiming(job, started)
				if job.reply != nil && len(job.reply.Sources) > 0 {
					m.logf("AI voice answered %s using web search%s. Press b for the reply and sources.", clean(job.user.Name), timing)
				} else {
					m.logf("AI voice → %s%s: %s", clean(job.user.Name), timing, job.text)
				}
			} else {
				m.logf("AI greeter: %s", job.text)
			}
		}
	case "greeting-waiting", "greeting-paused", "greeting-resumed":
		if job := l.greetings.job; job != nil && job.id == ev.ID {
			job.waiting = ev.Type == "greeting-waiting"
			if ev.Type == "greeting-paused" && job.request != nil && ev.AtMS != 0 {
				m.recordAideRequest(*job.request, time.UnixMilli(ev.AtMS), aideTimingEvent{Stage: "playback_pause", JobID: job.id})
			}
			job.paused = ev.Type == "greeting-paused"
			if job.waiting && job.request != nil && ev.AtMS != 0 {
				m.recordAideRequest(*job.request, time.UnixMilli(ev.AtMS), aideTimingEvent{Stage: "floor_wait", JobID: job.id})
			}
		}
	case "transcript-audio", "transcript-state", "transcript-gap", "transcript-activity":
		return m.roomAudio(ev)
	case "greeting-ended", "greeting-error":
		if s := l.aide.session; s != nil && s.voiceStopAck.JobID != "" && s.voiceStopAck.JobID == ev.ID {
			if ev.Why == "stop_command" && ev.AtMS != 0 {
				event := s.voiceStopAck
				event.Stage = "voice_stop_worker"
				if ev.Type == "greeting-error" {
					event.Reason = "sdk_error"
					m.logf("Voice playback failed: %s", ev.Message)
				}
				m.recordAideTiming(s, time.UnixMilli(ev.AtMS), event)
			}
			s.voiceStopAck = aideTimingEvent{}
		}
		if job := l.greetings.job; job != nil && job.id == ev.ID {
			if job.request != nil && (ev.Why == "freshness" || ev.Why == "floor") {
				m.recordAideRequest(*job.request, time.UnixMilli(ev.AtMS), aideTimingEvent{Stage: "expiry", Reason: ev.Why, JobID: job.id})
			}
			if job.request != nil && l.aide.enabled() {
				ended := time.Now()
				if ev.AtMS != 0 {
					ended = time.UnixMilli(ev.AtMS)
				}
				m.recordAideRequest(*job.request, ended, aideTimingEvent{Stage: "playback_finish", JobID: job.id, Reason: ev.Why})
				if ev.Why == "waiting_cancelled" && job.replacement != nil && time.Now().Before(job.replacement.expiresAt()) {
					l.aide.queue = append([]aideRequest{*job.replacement}, l.aide.queue...)
				}
			}
			if ev.Completed && job.request != nil && l.aide.enabled() {
				replyAt := time.Now()
				if l.aide.session.contextProfile && !l.aide.session.speakingFrom.IsZero() {
					replyAt = l.aide.session.speakingFrom
				}
				l.aide.session.history.add("reply", job.request.voiceLabel(), job.text, replyAt)
				ended := time.Now()
				if ev.AtMS != 0 {
					ended = time.UnixMilli(ev.AtMS)
				}
				l.aide.session.finishExchange(*job.request, job.text, ended)
				l.aide.session.lastReplyAt = time.Now()
				if job.request.via != "chime" {
					l.aide.session.replyTo, l.aide.session.replyEnded = job.user, time.Now()
				}
				m.refreshAideMemory()
			}
			if job.request != nil && l.aide.enabled() && !l.aide.session.speakingFrom.IsZero() && l.aide.session.speakingTo.IsZero() {
				l.aide.session.speakingTo = time.Now()
			}
			job.cancel()
			l.greetings.job = nil
			l.greetings.notBefore = time.Now().Add(600 * time.Millisecond)
			if ev.Type == "greeting-error" {
				m.logf("Voice playback failed: %s", ev.Message)
			}
			return greetingNext(l)
		}
	case "note":
		m.logf("%s", ev.Message)
	case "error":
		m.logf("Audio error: %s", ev.Message)
	case "fatal":
		l.fatal = true
		m.err = "Audio failed: " + ev.Message
	}
	return m.nextGreeting()
}

func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	if k == "ctrl+c" {
		return m.quit()
	}
	if m.screen == scrBusy {
		return m, nil
	}
	if m.asking {
		switch k {
		case "e":
			m.quitAfter = m.askQuit
			return m, m.leave(true)
		case "l":
			m.quitAfter = m.askQuit
			return m, m.leave(false)
		case "esc", "n", "q":
			m.asking = false
		}
		return m, nil
	}
	if m.picking {
		return m.pickerKey(k)
	}
	if m.showInfo {
		if k == "e" && m.infoTitle == aideMemoryTitle {
			return m, m.toggleTranscriptTranslation()
		}
		switch k {
		case "i", "esc", "q", "enter":
			m.showInfo = false
			return m, nil
		}
		var cmd tea.Cmd
		m.info, cmd = m.info.Update(msg)
		return m, cmd
	}
	if m.showHelp {
		switch k {
		case "?", "esc", "q", "enter":
			m.showHelp = false
			return m, nil
		}
		var cmd tea.Cmd
		m.help, cmd = m.help.Update(msg)
		return m, cmd
	}
	tabbed := m.screen == scrRooms || m.screen == scrFriends || m.screen == scrLive || m.screen == scrPeek
	if tabbed {
		tabs := 2
		if m.sh.live != nil {
			tabs = 3
		}
		m.err, m.note = "", ""
		switch k {
		case "a", "@", "b", "t", "y", "x":
			if m.sh.live == nil {
				m.note = "Join a room first to use AI voice."
				return m, nil
			}
			if m.roomShortcuts() {
				if k == "t" {
					m.openAideMemory()
					return m, nil
				}
				if k == "b" {
					m.openAideReply()
					return m, nil
				}
				if k == "a" {
					return m, m.toggleAide()
				}
				if k == "y" {
					return m, m.toggleChime()
				}
				if k == "x" {
					return m, m.clearAide()
				}
				return m, m.askAide()
			}
		case "?":
			m.showHelp = true
			m.help.GotoTop()
			return m, nil
		case "i":
			if l := m.sh.live; m.screen != scrLive || l.confirm == nil {
				m.infoFor()
				return m, nil
			}
		case "d":
			m.pend = enterNone
			return m, m.openPicker()
		case "tab":
			return m, m.setTab((m.tab() + 1) % tabs)
		case "shift+tab":
			return m, m.setTab((m.tab() + tabs - 1) % tabs)
		case "1":
			return m, m.setTab(tabRooms)
		case "2":
			return m, m.setTab(tabFriends)
		case "3":
			return m, m.setTab(tabRoom)
		}
	}
	m.err, m.note = "", ""

	move := func(cursor *int, n int) {
		switch k {
		case "up", "k":
			*cursor = max(*cursor-1, 0)
		case "down", "j":
			*cursor = min(*cursor+1, max(n-1, 0))
		}
	}

	switch m.screen {
	case scrSignIn:
		choices := m.signInChoices()
		move(&m.cursor, len(choices))
		switch k {
		case "q":
			return m, tea.Quit
		case "enter":
			if m.clubdeck != nil && m.cursor == 0 {
				m.client.sess = m.clubdeck
				return m, m.wait("Checking Clubdeck's login…", m.checkSession())
			}
			return m, m.ask(scrPhone, "+14155550123")
		}

	case scrPhone:
		switch k {
		case "esc":
			m.screen, m.cursor = scrSignIn, 0
		case "enter":
			m.phone = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(m.input.Value())
			if !strings.HasPrefix(m.phone, "+") || len(m.phone) < 8 {
				m.err = "Enter the number in international form, starting with + and the country code."
				return m, nil
			}
			c, phone := m.client, m.phone
			return m, m.wait("Asking Clubhouse to text a code to "+phone+"…", func() tea.Msg { return codeSentMsg{c.StartPhoneAuth(phone)} })
		default:
			return m.typed(msg)
		}

	case scrCode:
		switch k {
		case "esc":
			return m, m.ask(scrPhone, "+14155550123")
		case "enter":
			code := strings.TrimSpace(m.input.Value())
			if code == "" {
				return m, nil
			}
			c, phone := m.client, m.phone
			return m, m.wait("Signing in…", func() tea.Msg {
				sess, err := c.CompletePhoneAuth(phone, code)
				return signedInMsg{sess, err}
			})
		default:
			return m.typed(msg)
		}

	case scrRooms:
		move(&m.cursor, len(m.rooms))
		switch k {
		case "m":
			return m, m.loadMore()
		case "down", "j":
			if m.cursor >= len(m.rooms)-1 { // reached the end: bring in the next page
				return m, m.loadMore()
			}
		case "q":
			return m.quit()
		case "r":
			return m, m.wait("Loading rooms…", m.loadFeed())
		case "c":
			return m, m.ask(scrRoomCode, "room code or clubhouse.com/room/… link")
		case "n":
			return m, tea.Batch(m.ask(scrNewRoom, "room title"), m.loadHouses())
		case "o":
			if m.sh.live != nil {
				m.err = "Leave the room before signing out."
				return m, nil
			}
			os.Remove(sessionPath())
			m.client.sess, m.screen, m.cursor, m.rooms, m.friends, m.friendsLoaded = nil, scrSignIn, 0, nil, nil, false
			m.requests, m.requestsLoaded, m.showRequests = nil, false, false
			m.note = "Signed out of chtui."
		case "enter":
			if len(m.rooms) > 0 {
				return m, m.openPeek(m.rooms[m.cursor], "")
			}
		}

	case scrFriends:
		if k == "f" {
			m.showRequests = !m.showRequests
			if m.showRequests && !m.requestsLoaded {
				return m, m.loadRequests()
			}
			return m, nil
		}
		if m.showRequests {
			move(&m.rcursor, len(m.requests))
			switch k {
			case "q":
				return m.quit()
			case "esc":
				m.showRequests = false
			case "r":
				return m, m.loadRequests()
			case "enter", "backspace", "delete":
				if len(m.requests) == 0 {
					return m, nil
				}
				return m, m.answerRequest(m.requests[m.rcursor], k == "enter")
			}
			return m, nil
		}
		move(&m.fcursor, len(m.friends))
		switch k {
		case "q":
			return m.quit()
		case "r":
			return m, tea.Batch(m.loadFriends(), m.loadRequests())
		case "v":
			l := m.sh.live
			if len(m.friends) == 0 {
				return m, nil
			}
			f := m.friends[m.fcursor]
			switch {
			case l == nil:
				m.note = "Join or start a room first, then invite friends to it."
			case f.Room() == l.room.Channel:
				m.note = clean(f.Name) + " is already in the room."
			default:
				return m, m.invite(f)
			}
		case "enter":
			if len(m.friends) == 0 {
				return m, nil
			}
			f := m.friends[m.fcursor]
			if f.Room() == "" {
				m.note = f.Name + " is not in a room right now."
				return m, nil
			}
			return m, m.openPeek(Room{Channel: f.Room(), Topic: f.Channel.Title}, f.Name)
		}

	case scrRoomCode:
		switch k {
		case "esc":
			m.screen = scrRooms
		case "enter":
			if code := roomCode(m.input.Value()); code != "" {
				return m, m.openPeek(Room{Channel: code}, "")
			}
		default:
			return m.typed(msg)
		}

	case scrNewRoom:
		switch k {
		case "esc":
			m.screen = scrRooms
		case "tab":
			m.privacy = (m.privacy + 1) % len(privacyLevels)
		case "down":
			m.house = (m.house + 1) % (len(m.houses) + 1)
		case "up":
			m.house = (m.house + len(m.houses)) % (len(m.houses) + 1)
		case "enter":
			if topic := strings.TrimSpace(m.input.Value()); topic != "" {
				m.newTopic = topic
				return m, m.enter(enterCreate)
			}
		default:
			return m.typed(msg)
		}

	case scrAide:
		switch k {
		case "esc":
			m.screen = scrLive
		case "enter":
			return m, m.submitAide()
		default:
			return m.typed(msg)
		}
	case scrGif:
		l := m.sh.live
		switch k {
		case "esc":
			m.screen = scrLive
		case "tab":
			m.gifLoop = !m.gifLoop
		case "enter":
			typed := strings.TrimSpace(m.input.Value())
			if typed == "" {
				if l.gifLoop {
					m.stopGif()
					m.screen, m.note = scrLive, "GIF loop stopped. It clears when the last one expires."
				}
				return m, nil
			}
			id := giphyID(typed)
			if id == "" {
				m.err = "That is not a Giphy link or id."
				return m, nil
			}
			m.screen = scrLive
			return m, m.playGif(id, m.gifLoop)
		default:
			return m.typed(msg)
		}

	case scrPeek:
		switch k {
		case "esc", "q":
			m.screen = m.peekFrom
		case "r":
			return m, m.wait("Refreshing…", m.loadFeed())
		case "enter":
			return m, m.enter(enterStage)
		case "l":
			return m, m.enter(enterListen)
		}

	case scrLive:
		l := m.sh.live
		if l.confirm != nil { // answering "make X a moderator?"
			u := *l.confirm
			l.confirm = nil
			if k == "y" || k == "enter" {
				return m, m.makeModerator(u)
			}
			return m, nil
		}
		switch k {
		case "right":
			m.selectPerson(1)
		case "left":
			m.selectPerson(-1)
		case "enter":
			if u, ok := l.picked(); ok {
				switch {
				case u.UserID == m.client.sess.UserID:
					m.note = "That is you."
				case m.canInviteUp(u):
					return m, m.inviteToStage(u)
				case u.IsInvitedAsSpeaker:
					m.note = clean(u.Name) + " has already been invited to the stage."
				case !u.IsSpeaker:
					m.note = "Only a moderator can invite someone to the stage."
				case u.IsModerator:
					m.note = clean(u.Name) + " is already a moderator."
				case !m.canEnd():
					m.note = "Only a moderator can make someone a moderator."
				default:
					l.confirm = &u
				}
			}
		case "esc":
			if l.selected != 0 {
				l.selected = 0
				return m, nil
			}
			return m, m.askLeave(false)
		case "up", "k":
			m.scroll = max(m.scroll-1, 0)
		case "down", "j":
			m.scroll = min(m.scroll+1, m.roomScrollMax())
		case "v":
			cmd := m.setTab(tabFriends)
			m.showRequests = false
			m.note = "Move to a friend and press v to invite them to this room."
			return m, cmd
		case "g":
			return m, m.ask(scrGif, "giphy.com link or GIF id")
		case "p":
			l.stream.SetListen(!l.listen)
		case "w":
			return m, m.toggleGreetings()
		case "m":
			if l.onStage {
				l.muted = !l.muted
				if l.muted && l.aide.session != nil && l.aide.session.contextProfile {
					m.clearAide()
				}
				if l.muted {
					l.localSpeaking = false
					m.discardVoiceChecks(l.aide.session, "muted")
					m.haltGreeting(true)
				}
				l.stream.SetMuted(l.muted)
			}
		case "h":
			if !l.onStage {
				return m, m.raiseHand(!l.handUp)
			}
		case "s":
			if !l.onStage && !l.promoting {
				if m.device.Name == "" {
					m.err = "Pick an input first: press d."
					return m, nil
				}
				l.promoting = true
				m.logf("Asking to go on stage…")
				return m, m.goOnStage()
			}
		case "q":
			return m, m.askLeave(false)
		}
	}
	return m, nil
}

// quit leaves the room first, if we are in one, so the exit is clean.
func (m model) quit() (tea.Model, tea.Cmd) {
	if m.connecting { // finish joining first, so the room is left cleanly
		m.quitAfter, m.busy = true, "Finishing up before quitting…"
		return m, nil
	}
	if m.sh.live != nil {
		switch {
		case m.leaving:
			m.quitAfter = true
			return m, nil
		case m.asking: // a second Ctrl-C: leave without ending, and quit
			m.quitAfter = true
			return m, m.leave(false)
		}
		return m, m.askLeave(true)
	}
	return m, tea.Quit
}

const (
	pickInput = iota
	pickOutput
)

// pickerKey handles keys while the input picker is open.
func (m model) pickerKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "esc", "q", "d":
		m.picking, m.pend = false, enterNone
	case "tab", "right":
		if m.devices != nil {
			m.pickTab = (m.pickTab + 1) % 2
		}
	case "shift+tab", "left":
		if m.devices != nil {
			m.pickTab = (m.pickTab + 1) % 2
		}
	case "up", "k":
		switch m.pickTab {
		case pickOutput:
			m.outCursor = max(m.outCursor-1, 0)
		default:
			m.pickCursor = max(m.pickCursor-1, 0)
		}
	case "down", "j":
		switch m.pickTab {
		case pickOutput:
			m.outCursor = min(m.outCursor+1, max(len(m.outputs)-1, 0))
		default:
			m.pickCursor = min(m.pickCursor+1, max(len(m.devices)-1, 0))
		}
	case "enter":
		if m.pickTab == pickOutput {
			if len(m.outputs) == 0 {
				return m, nil
			}
			m.output, m.err = m.outputs[m.outCursor].Name, ""
			m.audio.output = m.output
			saveDevicePref(devicePref{Name: m.device.Name, Output: m.output})
			if l := m.sh.live; l != nil {
				l.stream.SetOutput(m.output) // switch in place
			} else {
				m.note = fmt.Sprintf("Rooms will play on %q.", m.output)
			}
			if m.pend == enterNone {
				m.picking = false
			} else {
				m.pickTab = pickInput // an input still has to be chosen
			}
			return m, nil
		}
		if len(m.devices) == 0 {
			return m, nil
		}
		m.device, m.picking, m.err = m.devices[m.pickCursor], false, ""
		saveDevicePref(devicePref{Name: m.device.Name, Output: m.output})
		if l := m.sh.live; l != nil && l.onStage {
			l.stream.SetDevice(m.device.Name) // switch the live stream in place
		}
		if m.pend != enterNone {
			return m, m.enter(m.pend)
		}
	}
	return m, nil
}

func (m model) typed(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

// roomCode accepts a bare room code or a clubhouse.com/room/<code> link.
func roomCode(s string) string {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "/") {
		if !strings.Contains(s, "://") {
			s = "https://" + s
		}
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		s = parts[len(parts)-1]
	}
	return s
}
