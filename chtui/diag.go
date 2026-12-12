package main

// Diagnostic mode: "chtui diag".
//
// Two accounts use one room the ordinary way. The listener joins, connects to
// the room's audio, keeps the membership alive, and leaves, exactly as the
// interface does (see enterCmd, pingTick, pollTick and closeLive in ui.go). The
// observer sits in the same room and keeps refreshing its people list. Every
// call and audio event is written, with one clock, to a log that the analysis
// in diag_analyze.go turns into an evidence table.
//
// Nothing here changes what is sent to Clubhouse or Agora: the same Client and
// Audio methods are called, in the same order, at the same intervals.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

type diagConfig struct {
	Room   string `json:"room"`
	Cycles int    `json:"cycles"` // times the listener joins and leaves

	Stay   time.Duration `json:"stay_ns"`   // how long the listener stays each time
	Away   time.Duration `json:"away_ns"`   // pause between leaving and joining again
	Settle time.Duration `json:"settle_ns"` // observer alone in the room before the listener first joins
	Linger time.Duration `json:"linger_ns"` // observer keeps watching after the last leave

	PollEvery time.Duration `json:"poll_every_ns"` // get_channel; the interface uses 10s
	PingEvery time.Duration `json:"ping_every_ns"` // active_ping; the interface uses 30s

	// What counts as a mismatch rather than ordinary delay.
	Grace     time.Duration `json:"grace_ns"`     // a list may lag a join or leave by this much
	MinAbsent int           `json:"min_absent"`   // consecutive contrary answers needed, after the grace
	AudioGap  time.Duration `json:"audio_gap_ns"` // longest gap between receive readings still counted as continuous

	Reconnect     bool `json:"reconnect"`      // drop and remake the audio connection mid-stay
	ObserverAudio bool `json:"observer_audio"` // the observer connects to the audio too, as the interface would
	Quiet         bool `json:"quiet"`          // do not play the room out loud
	Mock          bool `json:"mock"`
}

func defaultDiagConfig() diagConfig {
	return diagConfig{Cycles: 2, Stay: 90 * time.Second, Away: 45 * time.Second, Settle: 15 * time.Second, Linger: 45 * time.Second,
		PollEvery: 10 * time.Second, PingEvery: 30 * time.Second, Grace: 20 * time.Second, MinAbsent: 2, AudioGap: 6 * time.Second,
		Reconnect: true, ObserverAudio: true}
}

// diagEvent is one line of the log. Times are in "ms": milliseconds since the
// run started on this machine's monotonic clock, so both accounts share it.
type diagEvent struct {
	T     string `json:"t"` // wall clock, UTC
	Ms    int64  `json:"ms"`
	Actor string `json:"actor"` // listener, observer or diag
	Event string `json:"event"`
	Phase int    `json:"phase,omitempty"` // which join-leave cycle of the listener

	// An API call ("http"). Ms is when the answer arrived.
	Call   string `json:"call,omitempty"`
	Seq    int64  `json:"seq,omitempty"`
	SentMs int64  `json:"sent_ms,omitempty"`
	DurMs  int64  `json:"dur_ms,omitempty"`
	HTTP   int    `json:"http,omitempty"`
	OK     *bool  `json:"ok,omitempty"`
	Err    string `json:"err,omitempty"`
	Date   string `json:"server_date,omitempty"`
	Age    string `json:"server_age,omitempty"`

	// What a people list said. Other people in the room are only counted.
	Users          *int  `json:"users,omitempty"`
	NumAll         *int  `json:"num_all,omitempty"`
	ListenerListed *bool `json:"listener_listed,omitempty"`
	ObserverListed *bool `json:"observer_listed,omitempty"`
	TokenReturned  *bool `json:"token_returned,omitempty"`
	ShouldLeave    *bool `json:"should_leave,omitempty"`

	// chtui's simulated list ("simulated_display") was replaced by the answer to
	// call FromSeq. This is not the official app's screen.
	FromSeq    int64 `json:"from_seq,omitempty"`
	OutOfOrder bool  `json:"out_of_order,omitempty"` // an older answer replaced a newer one

	// Audio.
	Stream        int     `json:"stream,omitempty"` // which audio connection of this actor
	State         string  `json:"state,omitempty"`
	Why           string  `json:"why,omitempty"`
	RxBytes       *int64  `json:"rx_bytes,omitempty"`       // audio bytes received on this connection so far
	RxDelta       *int64  `json:"rx_delta,omitempty"`       // of which since the previous reading
	RxKbps        float64 `json:"rx_kbps,omitempty"`        //
	RemoteStreams *int    `json:"remote_streams,omitempty"` // remote streams with a receive bitrate since the previous reading
	SpeakMax      *int    `json:"speak_max,omitempty"`      // loudest decoded remote level since the previous reading, 0-100

	Note       string      `json:"note,omitempty"`
	Cfg        *diagConfig `json:"config,omitempty"`
	ListenerID int64       `json:"listener_id,omitempty"`
	ObserverID int64       `json:"observer_id,omitempty"`
}

func ptr[T any](v T) *T { return &v }

// recorder stamps events, strips credentials from them, and keeps them.
type recorder struct {
	mu      sync.Mutex
	start   time.Time
	out     io.Writer
	events  []diagEvent
	secrets []string
}

func newRecorder(out io.Writer) *recorder { return &recorder{start: time.Now(), out: out} }

func (r *recorder) ms(t time.Time) int64 { return t.Sub(r.start).Milliseconds() }

// secret marks a value that must never reach the log.
func (r *recorder) secret(vals ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range vals {
		if len(v) >= 6 {
			r.secrets = append(r.secrets, v)
		}
	}
}

// Anything long and random-looking is treated as a credential even if we were not told about it.
var tokenLike = regexp.MustCompile(`[A-Za-z0-9+/=_\-]{24,}`)

func (r *recorder) scrub(s string) string {
	for _, v := range r.secrets {
		s = strings.ReplaceAll(s, v, "[redacted]")
	}
	return tokenLike.ReplaceAllString(s, "[redacted]")
}

// add records e as having happened at when.
func (r *recorder) add(when time.Time, e diagEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e.T, e.Ms = when.UTC().Format("2006-01-02T15:04:05.000Z"), r.ms(when)
	e.Err, e.Note, e.Why = r.scrub(e.Err), r.scrub(e.Note), r.scrub(e.Why)
	r.events = append(r.events, e)
	if r.out != nil {
		raw, _ := json.Marshal(e)
		r.out.Write(append(raw, '\n'))
	}
}

func (r *recorder) now(e diagEvent) { r.add(time.Now(), e) }

func (r *recorder) all() []diagEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]diagEvent(nil), r.events...)
}

// audioStarter connects to a room's audio as a listener.
type audioStarter func(channel, token string, uid int64, listen bool) (*Stream, error)

// actor is one account taking part in the run.
type actor struct {
	name       string // "listener" or "observer"
	c          *Client
	audio      audioStarter // nil to stay out of the audio
	listen     bool         // play the room out loud
	rec        *recorder
	cfg        diagConfig
	listenerID int64
	observerID int64

	mu       sync.Mutex
	seq      int64
	shownSeq int64 // the call whose answer is on screen now
	streams  int
	wg       sync.WaitGroup
}

// call makes one API call through the ordinary client and logs how it went.
// fn fills in what the answer said.
func (a *actor) call(name string, phase int, fn func(c *Client, e *diagEvent) error) (diagEvent, error) {
	a.mu.Lock()
	a.seq++
	e := diagEvent{Actor: a.name, Event: "http", Call: name, Phase: phase, Seq: a.seq}
	a.mu.Unlock()
	var tr callTrace
	c := *a.c // a copy, so calls that overlap each get their own trace
	c.trace = func(t callTrace) { tr = t }
	sent := time.Now()
	err := fn(&c, &e)
	done := time.Now()
	if !tr.Sent.IsZero() {
		sent, done = tr.Sent, tr.Done
	}
	e.SentMs, e.DurMs, e.HTTP, e.Date, e.Age, e.OK = a.rec.ms(sent), done.Sub(sent).Milliseconds(), tr.HTTP, tr.Date, tr.Age, ptr(err == nil)
	if err != nil {
		e.Err = err.Error()
	}
	a.rec.add(done, e)
	return e, err
}

// listed notes in e who a people list contains.
func (a *actor) listed(e *diagEvent, room Room) {
	var l, o bool
	for _, u := range room.Users {
		l = l || u.UserID == a.listenerID
		o = o || u.UserID == a.observerID
	}
	e.Users, e.ListenerListed, e.ObserverListed = ptr(len(room.Users)), ptr(l), ptr(o)
	if room.NumAll > 0 {
		e.NumAll = ptr(room.NumAll)
	}
}

// show records what chtui's own interface would have on screen, by the rule
// usersMsg follows: whichever answer arrives last wins, and a failed refresh
// leaves the old list up. It is a simulation of chtui's list from the API
// answers, not an observation of the official Clubhouse app.
func (a *actor) show(e diagEvent) {
	a.mu.Lock()
	stale := e.Seq < a.shownSeq
	a.shownSeq = e.Seq
	a.mu.Unlock()
	a.rec.now(diagEvent{Actor: a.name, Event: "simulated_display", Phase: e.Phase, FromSeq: e.Seq, SentMs: e.SentMs, OutOfOrder: stale,
		Users: e.Users, ListenerListed: e.ListenerListed, ObserverListed: e.ObserverListed})
}

func (a *actor) poll(phase int) {
	e, err := a.call("get_channel", phase, func(c *Client, e *diagEvent) error {
		room, err := c.Channel(a.cfg.Room)
		if err == nil {
			a.listed(e, room)
		}
		return err
	})
	if err == nil {
		a.show(e)
	}
}

// visit is one ordinary stay in the room: join, connect to the audio, keep
// alive and refresh the people list, then disconnect the audio and leave.
// It ends after stay, or when until closes, or when ctx is cancelled; it
// always leaves the room it joined.
func (a *actor) visit(ctx context.Context, phase int, stay time.Duration, until <-chan struct{}, joined chan<- error) {
	rec, cfg := a.rec, a.cfg
	var room *Room
	e, err := a.call("join_channel", phase, func(c *Client, e *diagEvent) error {
		var err error
		if room, _, err = c.Join(cfg.Room, false); err == nil {
			rec.secret(room.Token)
			e.TokenReturned = ptr(room.Token != "")
			a.listed(e, *room)
		}
		return err
	})
	if err == nil && room.Token == "" {
		err = errors.New("no audio token was returned")
	}
	leave := func() {
		a.call("leave_channel", phase, func(c *Client, e *diagEvent) error { return c.Leave(cfg.Room) })
		a.wg.Wait() // refreshes still in flight are logged before we go on
	}
	if err != nil {
		if room != nil {
			leave()
		}
		if joined != nil {
			joined <- err
		}
		return
	}
	a.show(e)
	if joined != nil {
		joined <- nil
	}

	var stream *Stream
	var events <-chan AudioEvent
	var id int
	var lastRx int64
	var speakMax, remote int
	restarts, wantStop := 0, false
	start := func() bool {
		if a.audio == nil {
			return true
		}
		a.mu.Lock()
		a.streams++
		id = a.streams
		a.mu.Unlock()
		s, err := a.audio(cfg.Room, room.Token, a.c.sess.UserID, a.listen)
		if err != nil {
			rec.now(diagEvent{Actor: a.name, Event: "audio_error", Phase: phase, Stream: id, Note: err.Error()})
			return false
		}
		stream, events, lastRx, speakMax, remote = s, s.Events, 0, 0, 0
		rec.now(diagEvent{Actor: a.name, Event: "audio_start", Phase: phase, Stream: id})
		return true
	}
	stop := func(why string) {
		if stream != nil {
			stream.Stop()
			rec.now(diagEvent{Actor: a.name, Event: "audio_stop", Phase: phase, Stream: id, Why: why})
		}
		stream, events = nil, nil
	}
	if !start() {
		leave()
		return
	}

	poll, ping := time.NewTicker(cfg.PollEvery), time.NewTicker(cfg.PingEvery)
	defer poll.Stop()
	defer ping.Stop()
	var end, reconnect <-chan time.Time
	if stay > 0 {
		end = time.After(stay)
		if cfg.Reconnect && a.audio != nil {
			reconnect = time.After(stay / 2)
		}
	}
	over := make(chan string, 1) // the keep-alive says the room is over for us
	refresh := func() {
		a.wg.Add(1)
		go func() { defer a.wg.Done(); a.poll(phase) }()
	}
	why := ""
	for why == "" {
		select {
		case <-ctx.Done():
			why = "interrupted"
		case <-until:
			why = "run finished"
		case <-end:
			why = "stay finished"
		case why = <-over:
		case <-poll.C:
			refresh()
		case <-ping.C:
			a.wg.Add(1)
			go func() {
				defer a.wg.Done()
				var gone bool
				_, err := a.call("active_ping", phase, func(c *Client, e *diagEvent) error {
					var err error
					gone, err = c.Ping(cfg.Room)
					e.ShouldLeave = ptr(gone)
					return err
				})
				if err == nil && gone {
					select {
					case over <- "the keep-alive said to leave":
					default:
					}
				}
			}()
		case <-reconnect:
			// What the interface does when the audio helper has to be replaced:
			// a new connection with the token the room already gave us.
			rec.now(diagEvent{Actor: a.name, Event: "audio_reconnect", Phase: phase, Stream: id})
			stop("reconnect")
			time.Sleep(min(time.Second, cfg.PollEvery/10))
			if !start() {
				why = "audio could not be reconnected"
			}
		case ev, ok := <-events:
			if !ok { // the helper stopped by itself: restart it up to 3 times, as the interface does
				rec.now(diagEvent{Actor: a.name, Event: "audio_ended", Phase: phase, Stream: id})
				stream, events = nil, nil
				if restarts++; wantStop || restarts > 3 {
					why = "audio stopped"
					break
				}
				time.Sleep(min(time.Second, cfg.PollEvery/10))
				if !start() {
					why = "audio could not be restarted"
				}
				break
			}
			ae := diagEvent{Actor: a.name, Phase: phase, Stream: id}
			switch ev.Type {
			case "state":
				ae.Event, ae.State = "audio_state", ev.State
				wantStop = wantStop || ev.State == "failed"
				if ev.State == "failed" {
					why = "the audio server refused the connection"
				}
			case "joined", "rejoined", "connection-lost":
				ae.Event = "audio_" + strings.ReplaceAll(ev.Type, "-", "_")
			case "speakers":
				for _, s := range ev.Speakers {
					speakMax = max(speakMax, s.Level)
				}
				continue
			case "rx-audio":
				if ev.Kbps > 0 {
					remote++
				}
				continue
			case "rx-state":
				ae.Event, ae.State, ae.Why = "audio_remote_state", ev.State, ev.Why
			case "stats":
				ae.Event, ae.RxBytes, ae.RxDelta, ae.RxKbps = "audio_stats", ptr(ev.RxBytes), ptr(ev.RxBytes-lastRx), ev.RxKbps
				ae.SpeakMax, ae.RemoteStreams = ptr(speakMax), ptr(remote)
				lastRx, speakMax, remote = ev.RxBytes, 0, 0
			case "user-joined", "user-left": // someone came on or off stage: the interface refreshes its list
				ae.Event = "audio_" + strings.ReplaceAll(ev.Type, "-", "_")
				refresh()
			case "error", "fatal", "note":
				ae.Event, ae.Note = "audio_"+ev.Type, ev.Message
				wantStop = wantStop || ev.Type == "fatal"
			default:
				continue
			}
			rec.now(ae)
		}
	}
	rec.now(diagEvent{Actor: a.name, Event: "visit_end", Phase: phase, Why: why})
	stop(why) // audio first, then the room: the order closeLive uses
	leave()
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// runDiag carries out the whole run and returns its events.
func runDiag(ctx context.Context, cfg diagConfig, rec *recorder, listener, observer *actor) error {
	for _, a := range []*actor{listener, observer} {
		a.rec, a.cfg, a.listenerID, a.observerID = rec, cfg, listener.c.sess.UserID, observer.c.sess.UserID
		rec.secret(a.c.sess.Token, a.c.sess.DeviceID)
	}
	rec.now(diagEvent{Actor: "diag", Event: "run_start", Cfg: &cfg, ListenerID: listener.listenerID, ObserverID: listener.observerID})
	defer func() { rec.now(diagEvent{Actor: "diag", Event: "run_end"}) }()

	obsDone, obsJoined, obsGone := make(chan struct{}), make(chan error, 1), make(chan struct{})
	go func() { defer close(obsGone); observer.visit(ctx, 0, 0, obsDone, obsJoined) }()
	defer func() { close(obsDone); <-obsGone }()
	if err := <-obsJoined; err != nil {
		return fmt.Errorf("the observer could not join the room: %w", err)
	}
	if !sleepCtx(ctx, cfg.Settle) {
		return ctx.Err()
	}
	for phase := 1; phase <= cfg.Cycles; phase++ {
		rec.now(diagEvent{Actor: "diag", Event: "phase_start", Phase: phase})
		joined := make(chan error, 1)
		listener.visit(ctx, phase, cfg.Stay, nil, joined)
		if err := <-joined; err != nil {
			rec.now(diagEvent{Actor: "diag", Event: "phase_failed", Phase: phase, Note: err.Error()})
		}
		rec.now(diagEvent{Actor: "diag", Event: "phase_end", Phase: phase})
		pause := cfg.Away
		if phase == cfg.Cycles {
			pause = cfg.Linger
		}
		if !sleepCtx(ctx, pause) {
			return ctx.Err()
		}
	}
	return nil
}

func readEvents(path string) ([]diagEvent, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []diagEvent
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	for sc.Scan() {
		var e diagEvent
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			return nil, fmt.Errorf("%s: not a diagnostic log", path)
		}
		out = append(out, e)
	}
	return out, sc.Err()
}

const diagUsage = `chtui diag measures whether hearing a room and being listed in it stay in step.

  chtui diag --mock [--scenario NAME]     run against a built-in mock API and simulated audio
  chtui diag --analyze events.jsonl       rebuild the report from a saved log
  chtui diag --room CHANNEL --listener-account NAME --observer-account NAME --confirm-test
                                          run live, in your own test room, with two consenting test accounts

Sign each test account in first:  chtui login NAME   (list them with: chtui accounts)
--listener-session FILE and --observer-session FILE still take a login file instead
of a name. The two must be different Clubhouse accounts.

It measures two things only: audio bytes received on the listener's connection,
and the observer account's get_channel answers. The "simulated display" rows
apply chtui's own list rule to those answers; the official app's screen is not
observed. A missing listener may mean a late, partial or filtered list; it does
not show what the service's backend knows.

`

// diagMain is "chtui diag". It returns the exit code.
func diagMain(args []string) int {
	cfg := defaultDiagConfig()
	fs := flag.NewFlagSet("chtui diag", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, diagUsage); fs.PrintDefaults() }
	mock := fs.Bool("mock", false, "use the built-in mock API and simulated audio; nothing leaves this machine")
	scenario := fs.String("scenario", "consistent", "mock scenario: "+strings.Join(mockScenarioNames(), ", "))
	analyze := fs.String("analyze", "", "write the report for a saved events.jsonl and exit")
	listenerFile := fs.String("listener-session", "", "session file of the test account that listens")
	observerFile := fs.String("observer-session", "", "session file of the test account that watches the people list")
	listenerAccount := fs.String("listener-account", "", "saved account (see `chtui accounts`) that listens; instead of --listener-session")
	observerAccount := fs.String("observer-account", "", "saved account that watches the people list; instead of --observer-session")
	confirm := fs.Bool("confirm-test", false, "confirms --room is a room you set up for this test and both accounts' owners agreed to it")
	outDir := fs.String("out", "", "directory for events.jsonl and report.md (default diag-runs/<time>)")
	clubdeck := fs.String("clubdeck", "/Applications/Clubdeck.app", "path to Clubdeck.app, which provides the Agora audio SDK")
	api := fs.String("api", defaultAPI, "Clubhouse API root")
	fs.StringVar(&cfg.Room, "room", "", "channel id of the test room")
	fs.IntVar(&cfg.Cycles, "cycles", cfg.Cycles, "times the listener joins and leaves")
	fs.DurationVar(&cfg.Stay, "stay", cfg.Stay, "how long the listener stays each time")
	fs.DurationVar(&cfg.Away, "away", cfg.Away, "pause between leaving and joining again")
	fs.DurationVar(&cfg.Settle, "settle", cfg.Settle, "observer alone in the room before the listener first joins")
	fs.DurationVar(&cfg.Linger, "linger", cfg.Linger, "how long the observer keeps watching after the last leave")
	fs.DurationVar(&cfg.Grace, "grace", cfg.Grace, "delay a people list is allowed before a difference counts")
	fs.IntVar(&cfg.MinAbsent, "min-absent", cfg.MinAbsent, "consecutive contrary lists needed, after the grace, to report a mismatch")
	fs.BoolVar(&cfg.Reconnect, "reconnect", cfg.Reconnect, "remake the listener's audio connection halfway through each stay")
	fs.BoolVar(&cfg.ObserverAudio, "observer-audio", cfg.ObserverAudio, "the observer connects to the room's audio too (silently)")
	fs.BoolVar(&cfg.Quiet, "quiet", false, "do not play the room out loud on the listener either")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(os.Stderr, "chtui diag: "+format+"\n", a...)
		return 1
	}

	if *analyze != "" {
		events, err := readEvents(*analyze)
		if err != nil {
			return fail("%v", err)
		}
		fmt.Print(analyzeDiag(events).Markdown())
		return 0
	}

	var listener, observer *actor
	if *mock {
		sc, ok := mockScenarios[*scenario]
		if !ok {
			return fail("unknown scenario %q; choose one of: %s", *scenario, strings.Join(mockScenarioNames(), ", "))
		}
		var stop func()
		cfg, listener, observer, stop = mockSetup(sc)
		defer stop()
	} else {
		var missing []string
		if cfg.Room == "" {
			missing = append(missing, "--room CHANNEL: the channel id of a room you set up for this test")
		}
		if *listenerFile == "" && *listenerAccount == "" {
			missing = append(missing, "--listener-account NAME: a test account signed in with `chtui login NAME` (or --listener-session FILE)")
		}
		if *observerFile == "" && *observerAccount == "" {
			missing = append(missing, "--observer-account NAME: a second, different test account, signed in the same way (or --observer-session FILE)")
		}
		if !*confirm {
			missing = append(missing, "--confirm-test: your confirmation that the room is a test room and both accounts' owners agreed")
		}
		if len(missing) > 0 {
			return fail("a live run needs:\n  %s\nNothing was sent. Use --mock to try it offline.", strings.Join(missing, "\n  "))
		}
		// Both logins are read and compared before anything is sent anywhere.
		listenerSess, observerSess, err := diagSessions(*listenerFile, *listenerAccount, *observerFile, *observerAccount)
		if err != nil {
			return fail("%v\nNothing was sent.", err)
		}
		audio := Audio{clubdeck: *clubdeck, appID: defaultAgoraKey, bitrate: 192, diag: true}
		if err := audio.check(); err != nil {
			return fail("%v", err)
		}
		mk := func(name string, sess *Session, listen bool) (*actor, error) {
			c := newClient(*api)
			c.sess = sess
			if err := c.Me(); err != nil {
				return nil, fmt.Errorf("the %s account's login was not accepted: %w", name, err)
			}
			au := audio
			if sess.AgoraKey != "" {
				au.appID = sess.AgoraKey
			}
			return &actor{name: name, c: c, listen: listen, audio: func(channel, token string, uid int64, listen bool) (*Stream, error) {
				return au.Start(channel, token, uid, false, "", listen, false)
			}}, nil
		}
		if listener, err = mk("listener", listenerSess, !cfg.Quiet); err != nil {
			return fail("%v", err)
		}
		if observer, err = mk("observer", observerSess, false); err != nil {
			return fail("%v", err)
		}
		if !cfg.ObserverAudio {
			observer.audio = nil
		}
	}

	dir := *outDir
	if dir == "" {
		dir = filepath.Join("diag-runs", time.Now().Format("20060102-150405"))
		defer os.WriteFile(filepath.Join("diag-runs", ".gitignore"), []byte("*\n"), 0o600) // logs name accounts and a room: keep them out of git
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fail("%v", err)
	}
	logFile, err := os.OpenFile(filepath.Join(dir, "events.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fail("%v", err)
	}
	defer logFile.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	total := cfg.Settle + time.Duration(cfg.Cycles)*cfg.Stay + time.Duration(cfg.Cycles-1)*cfg.Away + cfg.Linger
	fmt.Fprintf(os.Stderr, "Running in room %s for about %s. Ctrl-C stops early; both accounts still leave the room.\n", cfg.Room, total.Round(time.Second))
	rec := newRecorder(logFile)
	runErr := runDiag(ctx, cfg, rec, listener, observer)
	report := analyzeDiag(rec.all()).Markdown()
	if err := os.WriteFile(filepath.Join(dir, "report.md"), []byte(report), 0o600); err != nil {
		return fail("%v", err)
	}
	fmt.Print(report)
	fmt.Fprintf(os.Stderr, "\nLog: %s\nReport: %s\n", filepath.Join(dir, "events.jsonl"), filepath.Join(dir, "report.md"))
	if runErr != nil {
		return fail("the run did not finish: %v", runErr)
	}
	return 0
}
