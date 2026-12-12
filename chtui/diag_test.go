package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// Each mock scenario behaves in a known way; the report must say exactly that.
func TestDiagScenarios(t *testing.T) {
	cases := map[string]struct {
		want, never []string
		mismatches  int
	}{
		"consistent":    {want: []string{"joined", "audio-received", "appeared", "removed", "left", "simulated-display"}, never: []string{"audio-unverified", "unobserved"}},
		"delayed":       {want: []string{"appeared", "removed", "absent-within-grace"}},
		"stale":         {want: []string{"appeared", "removed"}},
		"flaky":         {want: []string{"appeared", "removed"}},
		"reordered":     {want: []string{"appeared", "removed"}},
		"hidden":        {want: []string{"audio-received", "absent-with-audio"}, never: []string{"appeared"}, mismatches: 2},
		"silent":        {want: []string{"audio-unverified", "appeared"}, never: []string{"audio-received"}},
		"hidden-silent": {want: []string{"audio-unverified", "absent-audio-unverified"}, never: []string{"absent-with-audio"}},
		"lingering":     {want: []string{"appeared", "listed-after-leave"}, never: []string{"removed"}, mismatches: 2},
		"join-fails":    {want: []string{"join-failed"}, never: []string{"appeared", "absent-with-audio", "audio-received"}},
	}
	if len(cases) != len(mockScenarios) {
		t.Fatalf("%d scenarios but %d test cases", len(mockScenarios), len(cases))
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cfg, listener, observer, stop := mockSetup(mockScenarios[name])
			defer stop()
			var log bytes.Buffer
			rec := newRecorder(&log)
			if err := runDiag(context.Background(), cfg, rec, listener, observer); err != nil {
				t.Fatal(err)
			}
			rep := analyzeDiag(rec.all())
			md := rep.Markdown()
			for _, code := range tc.want {
				if !rep.has(code) {
					t.Errorf("report lacks %q\n%s", code, md)
				}
			}
			for _, code := range tc.never {
				if rep.has(code) {
					t.Errorf("report has %q\n%s", code, md)
				}
			}
			if got := rep.count(stMismatch); got != tc.mismatches {
				t.Errorf("%d mismatches reported, want %d\n%s", got, tc.mismatches, md)
			}

			// No credential may reach the log or the report.
			for _, out := range []string{log.String(), md} {
				for _, secret := range []string{"mock-session-", "mock-agora-token", "MOCK-DEVICE", "0123456789abcdef"} {
					if strings.Contains(out, secret) {
						t.Errorf("credential %q leaked", secret)
					}
				}
			}

			// Ordinary behaviour: every join that succeeded is followed by a leave, and both accounts kept pinging.
			joins, leaves, pings := map[string]int{}, map[string]int{}, map[string]int{}
			for _, e := range rec.all() {
				if e.Event != "http" || e.OK == nil || !*e.OK {
					continue
				}
				switch e.Call {
				case "join_channel":
					joins[e.Actor]++
				case "leave_channel":
					leaves[e.Actor]++
				case "active_ping":
					pings[e.Actor]++
				}
			}
			for _, a := range []string{"listener", "observer"} {
				if joins[a] != leaves[a] {
					t.Errorf("%s joined %d times but left %d times", a, joins[a], leaves[a])
				}
				if joins[a] > 0 && pings[a] == 0 {
					t.Errorf("%s never sent a keep-alive", a)
				}
			}
			if name == "flaky" && !strings.Contains(md, "observer get_channel:") {
				t.Errorf("failed requests are not reported\n%s", md)
			}
		})
	}
}

// The same log analysed again from disk gives the same report.
func TestDiagReanalyze(t *testing.T) {
	cfg, listener, observer, stop := mockSetup(mockScenarios["consistent"])
	defer stop()
	var log bytes.Buffer
	rec := newRecorder(&log)
	if err := runDiag(context.Background(), cfg, rec, listener, observer); err != nil {
		t.Fatal(err)
	}
	path := t.TempDir() + "/events.jsonl"
	if err := writeFile(path, log.Bytes()); err != nil {
		t.Fatal(err)
	}
	events, err := readEvents(path)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := analyzeDiag(rec.all()).Markdown(), analyzeDiag(events).Markdown(); a != b {
		t.Errorf("re-analysis differs:\n%s\n---\n%s", a, b)
	}
}

// An interrupted run still leaves the room with both accounts.
func TestDiagInterrupted(t *testing.T) {
	cfg, listener, observer, stop := mockSetup(mockScenarios["consistent"])
	defer stop()
	ctx, cancel := context.WithTimeout(context.Background(), cfg.Settle+cfg.Stay/3)
	defer cancel()
	rec := newRecorder(nil)
	if err := runDiag(ctx, cfg, rec, listener, observer); err == nil {
		t.Fatal("an interrupted run reported success")
	}
	left := map[string]bool{}
	for _, e := range rec.all() {
		if e.Call == "leave_channel" && e.OK != nil && *e.OK {
			left[e.Actor] = true
		}
	}
	if !left["listener"] || !left["observer"] {
		t.Errorf("left the room: %v", left)
	}
}

// A live run refuses to start without a named room, two accounts and the confirmation.
func TestDiagLiveNeedsInputs(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"--room", "abc"},
		{"--room", "abc", "--listener-session", "a.json", "--observer-session", "b.json"},
		{"--listener-session", "a.json", "--observer-session", "b.json", "--confirm-test"},
	} {
		if code := diagMain(append(args, "--api", "http://127.0.0.1:1")); code == 0 {
			t.Errorf("diag %v started", args)
		}
	}
}

func writeFile(path string, data []byte) error { return os.WriteFile(path, data, 0o600) }

// Regression tests from review: reception must not be assumed across gaps, and
// thresholds mean answers in a row.

// A stretch with no readings, or between two audio connections, is unverified
// reception: lists asked in it cannot be "absent while receiving audio".
func TestDiagReceptionGapsAreUnverified(t *testing.T) {
	for _, reconnect := range []bool{false, true} {
		name := "telemetry-gap"
		if reconnect {
			name = "closed-connection-between-streams"
		}
		t.Run(name, func(t *testing.T) {
			cfg := defaultDiagConfig()
			cfg.Grace = time.Second
			events := []diagEvent{
				{Actor: "diag", Event: "run_start", Cfg: &cfg},
				{Actor: "listener", Event: "http", Call: "join_channel", Phase: 1, SentMs: 900, Ms: 1000, OK: ptr(true)},
				{Actor: "listener", Event: "audio_start", Phase: 1, Stream: 1, Ms: 1100},
				{Actor: "listener", Event: "audio_stats", Phase: 1, Stream: 1, Ms: 2000, RxDelta: ptr(int64(100))},
			}
			if reconnect {
				events = append(events,
					diagEvent{Actor: "listener", Event: "audio_stats", Phase: 1, Stream: 1, Ms: 4000, RxDelta: ptr(int64(100))},
					diagEvent{Actor: "listener", Event: "audio_stop", Phase: 1, Stream: 1, Ms: 4100})
			}
			events = append(events,
				diagEvent{Actor: "observer", Event: "http", Call: "get_channel", SentMs: 5000, Ms: 5100, OK: ptr(true), ListenerListed: ptr(false)},
				diagEvent{Actor: "observer", Event: "http", Call: "get_channel", SentMs: 6000, Ms: 6100, OK: ptr(true), ListenerListed: ptr(false)})
			stream := 1
			if reconnect {
				stream = 2
				events = append(events, diagEvent{Actor: "listener", Event: "audio_start", Phase: 1, Stream: 2, Ms: 7000})
			}
			events = append(events,
				diagEvent{Actor: "listener", Event: "audio_stats", Phase: 1, Stream: stream, Ms: 9000, RxDelta: ptr(int64(100))},
				diagEvent{Actor: "listener", Event: "http", Call: "leave_channel", Phase: 1, SentMs: 10000, Ms: 10100, OK: ptr(true)},
				diagEvent{Actor: "diag", Event: "run_end", Ms: 11000})
			rep := analyzeDiag(events)
			if rep.has("absent-with-audio") || rep.count(stMismatch) != 0 {
				t.Errorf("asserted audio reception during an unverified gap\n%s", rep.Markdown())
			}
			for _, code := range []string{"absent-audio-unverified", "audio-gap"} {
				if !rep.has(code) {
					t.Errorf("report lacks %q\n%s", code, rep.Markdown())
				}
			}
		})
	}
}

// With continuous readings on one connection the same two lists do count:
// the gap rule must not hide a real measurement.
func TestDiagContinuousReceptionStillCounts(t *testing.T) {
	cfg := defaultDiagConfig()
	cfg.Grace = time.Second
	events := []diagEvent{
		{Actor: "diag", Event: "run_start", Cfg: &cfg},
		{Actor: "listener", Event: "http", Call: "join_channel", Phase: 1, SentMs: 900, Ms: 1000, OK: ptr(true)},
		{Actor: "listener", Event: "audio_start", Phase: 1, Stream: 1, Ms: 1100},
	}
	for ms := int64(2000); ms <= 9000; ms += 1000 {
		events = append(events, diagEvent{Actor: "listener", Event: "audio_stats", Phase: 1, Stream: 1, Ms: ms, RxDelta: ptr(int64(100))})
	}
	events = append(events,
		diagEvent{Actor: "observer", Event: "http", Call: "get_channel", SentMs: 5000, Ms: 5100, OK: ptr(true), ListenerListed: ptr(false)},
		diagEvent{Actor: "observer", Event: "http", Call: "get_channel", SentMs: 6000, Ms: 6100, OK: ptr(true), ListenerListed: ptr(false)},
		diagEvent{Actor: "listener", Event: "http", Call: "leave_channel", Phase: 1, SentMs: 10000, Ms: 10100, OK: ptr(true)},
		diagEvent{Actor: "diag", Event: "run_end", Ms: 11000})
	if rep := analyzeDiag(events); !rep.has("absent-with-audio") {
		t.Errorf("continuous reception with two unlisted answers was not reported\n%s", rep.Markdown())
	}
}

// listed, absent, listed after a leave is not "two consecutive" lists.
func TestDiagAlternatingListsAfterLeave(t *testing.T) {
	cfg := defaultDiagConfig()
	cfg.Grace = time.Second
	events := []diagEvent{
		{Actor: "diag", Event: "run_start", Cfg: &cfg},
		{Actor: "listener", Event: "http", Call: "join_channel", Phase: 1, SentMs: 900, Ms: 1000, OK: ptr(true)},
		{Actor: "listener", Event: "http", Call: "leave_channel", Phase: 1, SentMs: 2000, Ms: 2100, OK: ptr(true)},
		{Actor: "observer", Event: "http", Call: "get_channel", SentMs: 4000, Ms: 4100, OK: ptr(true), ListenerListed: ptr(true)},
		{Actor: "observer", Event: "http", Call: "get_channel", SentMs: 5000, Ms: 5100, OK: ptr(true), ListenerListed: ptr(false)},
		{Actor: "observer", Event: "http", Call: "get_channel", SentMs: 6000, Ms: 6100, OK: ptr(true), ListenerListed: ptr(true)},
		{Actor: "diag", Event: "run_end", Ms: 7000},
	}
	rep := analyzeDiag(events)
	if rep.has("listed-after-leave") || rep.count(stMismatch) != 0 {
		t.Errorf("isolated answers met a consecutive-answer threshold\n%s", rep.Markdown())
	}
	if !rep.has("relisted-after-leave") {
		t.Errorf("alternating answers are not reported\n%s", rep.Markdown())
	}
}

// Alternating answers during a stay do not add up either: unlisted answers
// count only in an unbroken streak inside measured reception.
func TestDiagAlternatingListsDuringStay(t *testing.T) {
	cfg := defaultDiagConfig()
	cfg.Grace = time.Second
	events := []diagEvent{
		{Actor: "diag", Event: "run_start", Cfg: &cfg},
		{Actor: "listener", Event: "http", Call: "join_channel", Phase: 1, SentMs: 900, Ms: 1000, OK: ptr(true)},
		{Actor: "listener", Event: "audio_start", Phase: 1, Stream: 1, Ms: 1100},
	}
	for ms := int64(2000); ms <= 9000; ms += 1000 {
		events = append(events, diagEvent{Actor: "listener", Event: "audio_stats", Phase: 1, Stream: 1, Ms: ms, RxDelta: ptr(int64(100))})
	}
	for i, listed := range []bool{false, true, false, true, false} {
		at := int64(3000 + i*1000)
		events = append(events, diagEvent{Actor: "observer", Event: "http", Call: "get_channel", SentMs: at, Ms: at + 100, OK: ptr(true), ListenerListed: ptr(listed)})
	}
	events = append(events,
		diagEvent{Actor: "listener", Event: "http", Call: "leave_channel", Phase: 1, SentMs: 10000, Ms: 10100, OK: ptr(true)},
		diagEvent{Actor: "diag", Event: "run_end", Ms: 11000})
	if rep := analyzeDiag(events); rep.count(stMismatch) != 0 {
		t.Errorf("alternating answers reported as a mismatch\n%s", rep.Markdown())
	}
}
