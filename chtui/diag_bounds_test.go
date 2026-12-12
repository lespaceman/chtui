package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

// Boundaries of the analyzer's two rules: reception is continuous only where
// the readings support it, and thresholds mean answers in a row.

// stayLog builds the log of one stay, joined at t=1.0s and left at t=10.0s
// (answered 10.1s), with a 1s grace, the given listener audio events and the
// given observer requests.
func stayLog(audio []diagEvent, lists ...diagEvent) []diagEvent {
	cfg := defaultDiagConfig()
	cfg.Grace = time.Second
	events := []diagEvent{
		{Actor: "diag", Event: "run_start", Cfg: &cfg},
		{Actor: "listener", Event: "http", Call: "join_channel", Phase: 1, SentMs: 900, Ms: 1000, OK: ptr(true)},
	}
	events = append(events, audio...)
	events = append(events, lists...)
	return append(events,
		diagEvent{Actor: "listener", Event: "http", Call: "leave_channel", Phase: 1, SentMs: 10000, Ms: 10100, OK: ptr(true)},
		diagEvent{Actor: "diag", Event: "run_end", Ms: 20000})
}

func rxAt(stream int, ms, delta int64) diagEvent {
	return diagEvent{Actor: "listener", Event: "audio_stats", Phase: 1, Stream: stream, Ms: ms, RxDelta: ptr(delta)}
}

func rxEvery(stream int, from, to int64) (out []diagEvent) {
	for ms := from; ms <= to; ms += 1000 {
		out = append(out, rxAt(stream, ms, 100))
	}
	return out
}

func audioAt(event string, stream int, ms int64, state string) diagEvent {
	return diagEvent{Actor: "listener", Event: event, Phase: 1, Stream: stream, Ms: ms, State: state}
}

func listAt(ms int64, listed bool) diagEvent {
	return diagEvent{Actor: "observer", Event: "http", Call: "get_channel", SentMs: ms, Ms: ms + 100, OK: ptr(true), ListenerListed: ptr(listed)}
}

func failAt(ms int64) diagEvent {
	return diagEvent{Actor: "observer", Event: "http", Call: "get_channel", SentMs: ms, Ms: ms + 100, OK: ptr(false), Err: "boom"}
}

func join(parts ...[]diagEvent) (out []diagEvent) {
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// Two unlisted answers, asked at 5.0s and 6.0s, count as "while receiving"
// only if the readings vouch for that whole time on one connection.
func TestDiagReceptionBoundaries(t *testing.T) {
	gap := defaultDiagConfig().AudioGap.Milliseconds()
	cases := []struct {
		name     string
		audio    []diagEvent
		mismatch bool
	}{
		{"continuous readings on one connection", rxEvery(1, 2000, 9000), true},
		{"readings exactly AudioGap apart", []diagEvent{rxAt(1, 2000, 100), rxAt(1, 2000+gap, 100)}, true},
		{"readings 1ms more than AudioGap apart", []diagEvent{rxAt(1, 2000, 100), rxAt(1, 2001+gap, 100)}, false},
		{"a connection's first reading says nothing about earlier", []diagEvent{audioAt("audio_start", 1, 1100, ""), rxAt(1, 7000, 100)}, false},
		{"readings with no new bytes", join([]diagEvent{rxAt(1, 2000, 100)}, []diagEvent{rxAt(1, 3000, 0), rxAt(1, 4000, 0), rxAt(1, 5000, 0), rxAt(1, 6000, 0), rxAt(1, 7000, 0)}), false},
		{"byte counter reset", join(rxEvery(1, 2000, 5000), []diagEvent{rxAt(1, 5500, -400)}, rxEvery(1, 6000, 9000)), false},
		{"connection state change", join(rxEvery(1, 2000, 5000),
			[]diagEvent{audioAt("audio_state", 1, 5400, "reconnecting"), audioAt("audio_state", 1, 5600, "connected")}, rxEvery(1, 6000, 9000)), false},
		{"connection lost and rejoined by the SDK", join(rxEvery(1, 2000, 5000),
			[]diagEvent{audioAt("audio_connection_lost", 1, 5400, ""), audioAt("audio_rejoined", 1, 5600, "")}, rxEvery(1, 6000, 9000)), false},
		{"helper ended and restarted", join(rxEvery(1, 2000, 5000),
			[]diagEvent{audioAt("audio_ended", 1, 5200, ""), audioAt("audio_start", 2, 5300, "")}, rxEvery(2, 6000, 9000)), false},
		{"quick reconnect to a new connection", join(rxEvery(1, 2000, 5000),
			[]diagEvent{audioAt("audio_reconnect", 1, 5100, ""), audioAt("audio_stop", 1, 5200, ""), audioAt("audio_start", 2, 5300, "")}, rxEvery(2, 6000, 9000)), false},
		{"two connections never merge", []diagEvent{rxAt(1, 2000, 100), rxAt(2, 3000, 100), rxAt(1, 9000, 100), rxAt(2, 9500, 100)}, false},
		{"no audio events at all", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := analyzeDiag(stayLog(tc.audio, listAt(5000, false), listAt(6000, false)))
			if got := rep.has("absent-with-audio"); got != tc.mismatch {
				t.Errorf("absent-with-audio reported: %v, want %v\n%s", got, tc.mismatch, rep.Markdown())
			}
			if !tc.mismatch {
				if rep.count(stMismatch) != 0 {
					t.Errorf("a mismatch was reported\n%s", rep.Markdown())
				}
				if !rep.has("absent-audio-unverified") {
					t.Errorf("unlisted answers outside measured reception are not reported as unverified\n%s", rep.Markdown())
				}
			}
		})
	}
}

// Unlisted answers during a stay count only in an unbroken streak. Audio is
// continuous here from 1.5s to 9.5s; the grace ends at 2.0s.
func TestDiagAbsentStreakBoundaries(t *testing.T) {
	var audio []diagEvent
	for ms := int64(1500); ms <= 9500; ms += 500 {
		audio = append(audio, rxAt(1, ms, 100))
	}
	cases := []struct {
		name     string
		lists    []diagEvent
		mismatch bool
	}{
		{"two in a row after the grace", []diagEvent{listAt(3000, false), listAt(4000, false)}, true},
		{"first asked exactly at the grace", []diagEvent{listAt(2000, false), listAt(3000, false)}, true},
		{"first asked inside the grace", []diagEvent{listAt(1999, false), listAt(3000, false)}, false},
		{"only one", []diagEvent{listAt(3000, false)}, false},
		{"a failed request between them", []diagEvent{listAt(3000, false), failAt(3500), listAt(4000, false)}, false},
		{"a listed answer between them", []diagEvent{listAt(3000, false), listAt(3500, true), listAt(4000, false)}, false},
		{"a failure, then two in a row", []diagEvent{listAt(3000, false), failAt(3500), listAt(4000, false), listAt(5000, false)}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := analyzeDiag(stayLog(audio, tc.lists...))
			if got := rep.has("absent-with-audio"); got != tc.mismatch {
				t.Errorf("absent-with-audio reported: %v, want %v\n%s", got, tc.mismatch, rep.Markdown())
			}
		})
	}
}

// After the leave (answered at 10.1s; the grace ends at 11.1s), "still
// listed" needs answers in a row.
func TestDiagListedAfterLeaveBoundaries(t *testing.T) {
	cases := []struct {
		name     string
		lists    []diagEvent
		mismatch bool
	}{
		{"two in a row after the grace", []diagEvent{listAt(12000, true), listAt(13000, true)}, true},
		{"first asked exactly at the grace", []diagEvent{listAt(11100, true), listAt(12000, true)}, true},
		{"first asked inside the grace", []diagEvent{listAt(11099, true), listAt(12000, true)}, false},
		{"only one", []diagEvent{listAt(12000, true)}, false},
		{"listed, absent, listed", []diagEvent{listAt(12000, true), listAt(13000, false), listAt(14000, true)}, false},
		{"listed, failed request, listed", []diagEvent{listAt(12000, true), failAt(12500), listAt(13000, true)}, false},
		{"alternating throughout", []diagEvent{listAt(12000, true), listAt(13000, false), listAt(14000, true), listAt(15000, false), listAt(16000, true)}, false},
		{"absent, then two in a row", []diagEvent{listAt(12000, false), listAt(13000, true), listAt(14000, true)}, true},
		{"failed request, then two in a row", []diagEvent{listAt(12000, true), failAt(12500), listAt(13000, true), listAt(14000, true)}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := analyzeDiag(stayLog(nil, tc.lists...))
			if got := rep.has("listed-after-leave"); got != tc.mismatch {
				t.Errorf("listed-after-leave reported: %v, want %v\n%s", got, tc.mismatch, rep.Markdown())
			}
			if !tc.mismatch && rep.count(stMismatch) != 0 {
				t.Errorf("a mismatch was reported\n%s", rep.Markdown())
			}
		})
	}
}

// The simulated list is labelled as such in the log and the report, and the
// report keeps its limits explicit even when it reports a mismatch.
func TestDiagReportScope(t *testing.T) {
	cfg, listener, observer, stop := mockSetup(mockScenarios["hidden"])
	defer stop()
	var log bytes.Buffer
	rec := newRecorder(&log)
	if err := runDiag(context.Background(), cfg, rec, listener, observer); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(log.String(), `"event":"display"`) || !strings.Contains(log.String(), `"event":"simulated_display"`) {
		t.Error("the simulated list is not logged as simulated_display")
	}
	rep := analyzeDiag(rec.all())
	md := rep.Markdown()
	if !rep.has("absent-with-audio") || !rep.has("audio-gap") {
		t.Errorf("want both the mismatch and the unverified stretch around the reconnect\n%s", md)
	}
	for _, want := range []string{
		"nothing here observes the Clubhouse app's own screen",
		"partial, paginated or filtered",
		"does not establish that the service's backend is unaware",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("report lacks %q\n%s", want, md)
		}
	}

	// Where the simulated list does appear as a row, it says what it is.
	cfg, listener, observer, stop2 := mockSetup(mockScenarios["consistent"])
	defer stop2()
	rec = newRecorder(nil)
	if err := runDiag(context.Background(), cfg, rec, listener, observer); err != nil {
		t.Fatal(err)
	}
	if md := analyzeDiag(rec.all()).Markdown(); !strings.Contains(md, "Simulated displayed list") || !strings.Contains(md, "Not an observation of the Clubhouse app's screen") {
		t.Errorf("the simulated list row is not labelled\n%s", md)
	}
}
