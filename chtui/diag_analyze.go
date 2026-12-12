package main

// Turns a diagnostic log into an evidence table.
//
// The rules are deliberately conservative. A people list is one account's
// answer from one endpoint at one moment, so a listener missing from it counts
// as a mismatch only when it is missing from several answers in a row, all
// asked after a grace period, while received-audio bytes were being counted.
// Even then the report says what was observed, not why.

import (
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	stConsistent = "consistent"
	stTiming     = "within timing uncertainty"
	stMismatch   = "MISMATCH"
	stUnknown    = "inconclusive"
	stNote       = "note"
)

type finding struct {
	Code     string // stable name, for tests and for searching the report
	Phase    int    // 0 for the whole run
	Status   string
	Text     string
	Evidence string
}

type diagReport struct {
	Cfg          diagConfig
	Started      string
	ListenerID   int64
	ObserverID   int64
	Observations []finding
	Timing       [][3]string // source, measured, effect
	Unverified   [][3]string // explanation, why it is not established, what would test it
}

func (r diagReport) has(code string) bool {
	return slices.ContainsFunc(r.Observations, func(f finding) bool { return f.Code == code })
}

func (r diagReport) count(status string) (n int) {
	for _, f := range r.Observations {
		if f.Status == status {
			n++
		}
	}
	return n
}

type listSample struct {
	sent, recv int64
	listed     bool
	call       string
	users      int
	numAll     int
}

// span is a stretch of time in which one audio connection kept counting new received bytes.
type span struct {
	from, to int64
	stream   int
}

func secs(ms int64) string { return fmt.Sprintf("%.1fs", float64(ms)/1000) }
func at(ms int64) string   { return "t=" + secs(ms) }

func median(v []int64) int64 {
	if len(v) == 0 {
		return 0
	}
	s := slices.Clone(v)
	slices.Sort(s)
	return s[len(s)/2]
}

func gaps(times []int64) []int64 {
	var out []int64
	for i := 1; i < len(times); i++ {
		out = append(out, times[i]-times[i-1])
	}
	return out
}

func analyzeDiag(events []diagEvent) diagReport {
	r := diagReport{Cfg: defaultDiagConfig()}
	var endMs int64
	for _, e := range events {
		endMs = max(endMs, e.Ms)
		if e.Event == "run_start" && e.Cfg != nil {
			r.Cfg, r.Started, r.ListenerID, r.ObserverID = *e.Cfg, e.T, e.ListenerID, e.ObserverID
		}
	}
	cfg := r.Cfg
	grace, gap := cfg.Grace.Milliseconds(), cfg.AudioGap.Milliseconds()
	add := func(phase int, code, status, text, evidence string) {
		r.Observations = append(r.Observations, finding{code, phase, status, text, evidence})
	}

	// ---- sort the log into what each check needs ----
	var obs, self []listSample
	var displays []diagEvent
	joins, leaves := map[int]diagEvent{}, map[int]diagEvent{}
	stats := map[int][]diagEvent{}
	audio := map[int][]diagEvent{} // every audio event of the listener, in log order
	var obsFail []int64            // when the observer's failed list requests were sent
	connected := map[int]int64{}
	failed := map[string][]int64{}
	durs := map[string][]int64{}
	var skews []int64
	var ages, straddled, outOfOrder, truncated int
	var phases []int
	for _, e := range events {
		switch {
		case e.Event == "http":
			durs[e.Call] = append(durs[e.Call], e.DurMs)
			if e.OK == nil || !*e.OK {
				failed[e.Actor+" "+e.Call] = append(failed[e.Actor+" "+e.Call], e.Ms)
				if e.Actor == "observer" && e.Call == "get_channel" {
					obsFail = append(obsFail, e.SentMs)
				}
			}
			if e.Age != "" && e.Age != "0" {
				ages++
			}
			if d, err := http.ParseTime(e.Date); err == nil {
				if local, err := time.Parse("2006-01-02T15:04:05.000Z", e.T); err == nil {
					skews = append(skews, d.Sub(local).Milliseconds())
				}
			}
			if e.Actor == "listener" && e.Call == "join_channel" {
				joins[e.Phase] = e
				phases = append(phases, e.Phase)
			}
			if e.Actor == "listener" && e.Call == "leave_channel" {
				leaves[e.Phase] = e
			}
			if e.OK != nil && *e.OK && e.ListenerListed != nil {
				s := listSample{sent: e.SentMs, recv: e.Ms, listed: *e.ListenerListed, call: e.Call}
				if e.Users != nil {
					s.users = *e.Users
				}
				if e.NumAll != nil {
					s.numAll = *e.NumAll
					if s.users < s.numAll {
						truncated++
					}
				}
				if e.Actor == "observer" {
					obs = append(obs, s)
				} else if e.Call == "get_channel" {
					self = append(self, s)
				}
			}
		case (e.Event == "simulated_display" || e.Event == "display") && e.Actor == "observer": // "display" in older logs
			displays = append(displays, e)
			if e.OutOfOrder {
				outOfOrder++
			}
		case e.Actor == "listener" && strings.HasPrefix(e.Event, "audio_"):
			audio[e.Phase] = append(audio[e.Phase], e)
			if e.Event == "audio_stats" {
				stats[e.Phase] = append(stats[e.Phase], e)
			}
			if e.Event == "audio_state" && e.State == "connected" {
				if _, ok := connected[e.Phase]; !ok {
					connected[e.Phase] = e.Ms
				}
			}
		}
	}
	sort.Slice(obs, func(i, j int) bool { return obs[i].sent < obs[j].sent })
	slices.Sort(phases)
	phases = slices.Compact(phases)

	if len(phases) == 0 {
		add(0, "no-join", stUnknown, "The listener never called join_channel, so there is nothing to compare.", "")
	}

	// A failed list request between two answers means they were not consecutive
	// observations: something in between is unknown.
	failedBetween := func(a, b int64) bool {
		return slices.ContainsFunc(obsFail, func(f int64) bool { return f > a && f < b })
	}

	anyMismatch := false
	var selfIn, selfSeen int
	for i, p := range phases {
		join := joins[p]
		if join.OK == nil || !*join.OK {
			add(p, "join-failed", stUnknown, "join_channel failed, so the listener was never in the room this time.",
				fmt.Sprintf("sent %s, answered %s: %s", at(join.SentMs), at(join.Ms), join.Err))
			continue
		}
		joinSent, joinRecv := join.SentMs, join.Ms
		leave, left := leaves[p]
		leaveSent, leaveRecv := endMs, endMs
		leaveOK := false
		if left {
			leaveSent, leaveRecv = leave.SentMs, leave.Ms
			leaveOK = leave.OK != nil && *leave.OK
		}
		until := endMs // the after-leave window ends at the next join
		if i+1 < len(phases) {
			until = joins[phases[i+1]].SentMs
		}
		selfListed := "not reported"
		if join.ListenerListed != nil {
			selfListed = fmt.Sprint(*join.ListenerListed)
		}
		add(p, "joined", stNote, "The listener's join_channel succeeded.",
			fmt.Sprintf("sent %s, answered %s (%s, %d ms); audio token returned: %v; listener in its own join answer: %s",
				at(joinSent), at(joinRecv), join.T, join.DurMs, join.TokenReturned != nil && *join.TokenReturned, selfListed))

		// ---- audio: when were bytes really arriving? ----
		var rx []span
		var rxTotal int64
		var readings, rxReadings, heard, resets int
		var firstRx int64
		// A reading with new bytes says they arrived at some point since the
		// previous reading on the same connection. That vouches for the time in
		// between only when the two readings are on one connection, no more than
		// AudioGap apart, and nothing happened to the connection in between.
		// Otherwise the reading vouches for its own instant and nothing more:
		// the first reading of a connection, a reading after a longer silence
		// in the log, after a stop, a reconnect or a connection-state change,
		// or after the byte counter went backwards. No span joins two
		// connections, and time outside every span is unverified reception.
		prev := map[int]int64{} // per connection: the previous reading, if it can be built on
		for _, e := range audio[p] {
			switch e.Event {
			case "audio_stats":
			case "audio_state":
				if e.State != "connected" {
					delete(prev, e.Stream)
				}
				continue
			case "audio_start", "audio_stop", "audio_ended", "audio_reconnect", "audio_rejoined", "audio_connection_lost", "audio_fatal":
				delete(prev, e.Stream)
				continue
			default:
				continue
			}
			from, ok := prev[e.Stream]
			prev[e.Stream] = e.Ms
			readings++
			if e.SpeakMax != nil && *e.SpeakMax > 0 {
				heard++
			}
			if e.RxDelta == nil || *e.RxDelta <= 0 {
				if e.RxDelta != nil && *e.RxDelta < 0 {
					resets++ // the counter restarted: this reading is only a new baseline
				}
				continue
			}
			if rxReadings++; rxReadings == 1 {
				firstRx = e.Ms
			}
			rxTotal += *e.RxDelta
			if !ok || e.Ms-from > gap {
				from = e.Ms
			}
			if n := len(rx); n > 0 && rx[n-1].stream == e.Stream && from < e.Ms && from <= rx[n-1].to {
				rx[n-1].to = e.Ms
			} else {
				rx = append(rx, span{from, e.Ms, e.Stream})
			}
		}
		// A list answer counts as "while receiving" only if the whole request,
		// from sent to answered, lies inside one span.
		receiving := func(s listSample) bool {
			return slices.ContainsFunc(rx, func(sp span) bool { return sp.from < sp.to && sp.from <= s.sent && s.recv <= sp.to })
		}
		conn, wasConnected := connected[p]
		switch {
		case rxReadings > 0:
			var parts, holes []string
			// Unverified stretches: any time between two connections, however
			// short, and any longer stretch without readings on one connection.
			// The short waits for the first reading and before leaving are listed
			// only when longer than AudioGap; every break between spans is listed.
			edge := joinRecv
			hole := func(from, to int64) {
				holes = append(holes, fmt.Sprintf("%s to %s (%d ms)", at(from), at(to), to-from))
			}
			for i, sp := range rx {
				if sp.from == sp.to {
					parts = append(parts, fmt.Sprintf("at %s only (connection %d)", at(sp.from), sp.stream))
				} else {
					parts = append(parts, fmt.Sprintf("%s to %s (connection %d)", at(sp.from), at(sp.to), sp.stream))
				}
				if sp.from > edge && (i > 0 || sp.from-edge > gap) {
					hole(edge, sp.from)
				}
				edge = sp.to
			}
			if leaveSent-edge > gap {
				hole(edge, leaveSent)
			}
			text := fmt.Sprintf("%d of %d readings counted new bytes (%d bytes in all); %d readings also had a decoded remote level above 0; continuous reception measured %s; first new bytes counted %s after the join answer",
				rxReadings, readings, rxTotal, heard, strings.Join(parts, ", "), secs(firstRx-joinRecv))
			if resets > 0 {
				text += fmt.Sprintf("; the byte counter went backwards %d times, each treated as a break", resets)
			}
			add(p, "audio-received", stNote, "Audio bytes were received on the listener's connection.", text)
			if len(holes) > 0 {
				add(p, "audio-gap", stUnknown, "Between the stretches above, reception is unverified: the connection was closed or being remade, its state changed, readings were missing for longer than the allowed gap, or readings showed no new bytes. List answers that fall in these stretches are never counted as \"while receiving\".",
					strings.Join(holes, ", "))
			}
		case wasConnected:
			add(p, "audio-unverified", stUnknown, "The audio connection came up but no received audio was counted. A connection is not treated as reception; the room may simply have been silent.",
				fmt.Sprintf("connected at %s; %d readings, all with 0 new received bytes", at(conn), readings))
		default:
			add(p, "audio-unverified", stUnknown, "The listener's audio connection was never reported as connected.", fmt.Sprintf("%d readings", readings))
		}
		for _, e := range stats[p] {
			if left && e.Ms > leaveRecv && e.RxDelta != nil && *e.RxDelta > 0 {
				add(p, "audio-after-leave", stMismatch, "Audio bytes were still being received after leave_channel was answered.", at(e.Ms))
				anyMismatch = true
				break
			}
		}

		for _, s := range self {
			if s.sent >= joinRecv && s.recv <= leaveSent {
				selfIn++
				if s.listed {
					selfSeen++
				}
			}
		}

		// ---- the observer's lists while the listener was in the room ----
		var inside, after []listSample
		for _, s := range obs {
			switch {
			case s.sent >= joinRecv && s.recv <= leaveSent:
				inside = append(inside, s)
			case s.sent >= leaveRecv && s.recv <= until:
				after = append(after, s)
			case s.recv > joinSent && s.sent < joinRecv, s.recv > leaveSent && s.sent < leaveRecv:
				straddled++
			}
		}
		if len(inside) == 0 {
			add(p, "unobserved", stUnknown, "No observer list was both asked for and answered while the listener was in the room, so visibility was not measured.",
				fmt.Sprintf("joined %s to %s", at(joinRecv), at(leaveSent)))
		} else {
			first := slices.IndexFunc(inside, func(s listSample) bool { return s.listed })
			var present, presentRx int
			for _, s := range inside {
				if s.listed {
					present++
					if receiving(s) {
						presentRx++
					}
				}
			}
			if first >= 0 {
				lower := int64(0)
				if first > 0 {
					lower = inside[first-1].sent - joinRecv
				}
				status := stConsistent
				if lower > grace {
					status = stTiming // judged by the absent-run check below
				}
				add(p, "appeared", status, "The observer's get_channel listed the listener.",
					fmt.Sprintf("first listed in the answer asked %s, received %s: between %s and %s after the join answer; listed in %d of %d answers, %d of them wholly inside measured audio reception",
						at(inside[first].sent), at(inside[first].recv), secs(lower), secs(inside[first].recv-joinRecv), present, len(inside), presentRx))
			}
			// Runs of answers without the listener.
			for a := 0; a < len(inside); {
				if inside[a].listed {
					a++
					continue
				}
				b := a
				for b < len(inside) && !inside[b].listed {
					b++
				}
				run := inside[a:b]
				// lateRx is the longest unbroken streak of answers that were both
				// asked after the grace and wholly inside measured reception.
				// A failed request in between, or an answer outside measured
				// reception, starts the streak again.
				var late, lateRx, streak int
				last := int64(-1)
				for _, s := range run {
					if s.sent-joinRecv < grace {
						continue
					}
					late++
					if last >= 0 && failedBetween(last, s.sent) {
						streak = 0
					}
					last = s.sent
					if receiving(s) {
						streak++
						lateRx = max(lateRx, streak)
					} else {
						streak = 0
					}
				}
				ev := fmt.Sprintf("%d consecutive answers without the listener, asked %s to %s (%s to %s after the join answer); %d asked after the %s grace, at most %d in a row while audio bytes were measured arriving",
					len(run), at(run[0].sent), at(run[len(run)-1].sent), secs(run[0].sent-joinRecv), secs(run[len(run)-1].sent-joinRecv), late, secs(grace), lateRx)
				switch {
				case lateRx >= cfg.MinAbsent:
					add(p, "absent-with-audio", stMismatch, "Received audio bytes were measured on the listener's connection while the observer's get_channel answers did not list it.", ev)
					anyMismatch = true
				case late >= cfg.MinAbsent:
					add(p, "absent-audio-unverified", stUnknown, "The listener had joined but the observer's get_channel did not list it; audio reception was not confirmed at those moments.", ev)
				case a == 0:
					add(p, "absent-within-grace", stTiming, "The observer's first lists after the join did not have the listener yet.", ev)
				default:
					add(p, "absent-briefly", stTiming, "The listener dropped out of a list after having been in one; too brief to tell from a stale or odd answer.", ev)
				}
				a = b
			}
		}

		// ---- after leaving ----
		if !left {
			add(p, "no-leave", stUnknown, "No leave_channel answer was logged for this stay.", "")
			continue
		}
		note := fmt.Sprintf("sent %s, answered %s (%s, %d ms)", at(leaveSent), at(leaveRecv), leave.T, leave.DurMs)
		if !leaveOK {
			add(p, "leave-failed", stUnknown, "leave_channel failed, so the room may still have counted the listener.", note+": "+leave.Err)
			continue
		}
		add(p, "left", stNote, "The listener's leave_channel succeeded.", note)
		if len(after) == 0 {
			add(p, "unobserved-after-leave", stUnknown, "No observer list was asked for after the leave, so removal was not measured.", "")
			continue
		}
		gone := slices.IndexFunc(after, func(s listSample) bool { return !s.listed })
		// The longest unbroken streak of answers, asked after the grace, that
		// still listed the listener. An answer without it breaks the streak, and
		// so does a failed request in between, since what it would have said is
		// unknown. Answers asked inside the grace never count.
		var lateListed, streak, relisted int
		last := int64(-1)
		for i, s := range after {
			if last >= 0 && failedBetween(last, s.sent) {
				streak = 0
			}
			last = s.sent
			if !s.listed {
				streak = 0
				continue
			}
			if gone >= 0 && i > gone {
				relisted++
			}
			if s.sent-leaveRecv >= grace {
				streak++
				lateListed = max(lateListed, streak)
			}
		}
		switch {
		case lateListed >= cfg.MinAbsent:
			add(p, "listed-after-leave", stMismatch, "The observer's get_channel still listed the listener well after it left (and after its audio connection was closed).",
				fmt.Sprintf("%d consecutive answers asked more than %s after the leave answer still listed the listener; %d answers in all up to %s", lateListed, secs(grace), len(after), at(until)))
			anyMismatch = true
		case gone < 0:
			add(p, "removal-unseen", stTiming, "The listener was still listed in every answer after the leave, but the run did not watch for long enough to say more.",
				fmt.Sprintf("%d answers, the last asked %s after the leave answer", len(after), secs(after[len(after)-1].sent-leaveRecv)))
		case relisted > 0:
			add(p, "relisted-after-leave", stTiming, "After the leave, answers with and without the listener alternated; never enough in a row to tell from stale or odd answers.",
				fmt.Sprintf("first answer without it asked %s; %d later answers listed it again; longest streak listing it after the %s grace: %d (threshold %d)", at(after[gone].sent), relisted, secs(grace), lateListed, cfg.MinAbsent))
		default:
			lower := int64(0)
			if gone > 0 {
				lower = after[gone-1].sent - leaveRecv
			}
			add(p, "removed", stConsistent, "The observer's get_channel stopped listing the listener after it left.",
				fmt.Sprintf("first answer without it asked %s, received %s: between %s and %s after the leave answer", at(after[gone].sent), at(after[gone].recv), secs(lower), secs(after[gone].recv-leaveRecv)))
		}

		// ---- the simulated list: chtui's display rule applied to the answers; not any official app's screen ----
		var shownAt, hiddenAt int64 = -1, -1
		for _, d := range displays {
			if d.ListenerListed == nil {
				continue
			}
			if shownAt < 0 && d.Ms >= joinRecv && d.Ms <= leaveSent && *d.ListenerListed {
				shownAt = d.Ms
			}
			if hiddenAt < 0 && d.Ms >= leaveRecv && d.Ms <= until && !*d.ListenerListed {
				hiddenAt = d.Ms
			}
		}
		if shownAt >= 0 {
			text := fmt.Sprintf("simulated list first included the listener at %s, %s after the join answer", at(shownAt), secs(shownAt-joinRecv))
			if hiddenAt >= 0 {
				text += fmt.Sprintf("; it dropped the listener at %s, %s after the leave answer", at(hiddenAt), secs(hiddenAt-leaveRecv))
			} else {
				text += "; it had not dropped the listener by the end of the window"
			}
			add(p, "simulated-display", stNote, "Simulated displayed list: chtui's own display rule (last answer to arrive wins) applied to the observer's API answers. Not an observation of the Clubhouse app's screen.", text)
		}
	}

	if selfIn > 0 {
		add(0, "self-view", stNote, "The listener's own get_channel answers while it was in the room.", fmt.Sprintf("listed itself in %d of %d", selfSeen, selfIn))
	}
	if truncated > 0 {
		add(0, "list-shorter-than-total", stNote, "Some answers carried fewer people than the room's stated total, so a list may be partial.",
			fmt.Sprintf("%d answers had users < num_all", truncated))
	}

	// ---- timing uncertainty ----
	tm := func(src, measured, effect string) { r.Timing = append(r.Timing, [3]string{src, measured, effect}) }
	var obsTimes []int64
	for _, s := range obs {
		obsTimes = append(obsTimes, s.sent)
	}
	g := gaps(obsTimes)
	tm("Observer polling", fmt.Sprintf("%d answered lists; asked every %s (configured %s), longest gap %s", len(obs), secs(median(g)), cfg.PollEvery, secs(slices.Max(append(g, 0)))),
		"A join or leave is noticed at the next poll at the earliest; every appear and remove time above is a range, not an instant.")
	var calls []string
	for c := range durs {
		calls = append(calls, c)
	}
	slices.Sort(calls)
	var parts []string
	for _, c := range calls {
		parts = append(parts, fmt.Sprintf("%s median %d ms, max %d ms (n=%d)", c, median(durs[c]), slices.Max(durs[c]), len(durs[c])))
	}
	tm("Request duration", strings.Join(parts, "; "), "The server may have read the list at any point between a request being sent and answered; both times are logged.")
	var allStats []int64
	for _, p := range phases {
		for _, e := range stats[p] {
			allStats = append(allStats, e.Ms)
		}
	}
	tm("Audio readings", fmt.Sprintf("%d readings, typically %s apart", len(allStats), secs(median(gaps(allStats)))),
		"Received bytes are known per reading, not per packet; a list answer counts as \"while receiving\" only if the whole request falls inside one unbroken run of readings with new bytes on one connection, no two more than "+cfg.AudioGap.String()+" apart. Everything else is unverified reception.")
	if len(failed) == 0 {
		tm("Failed requests", "none", "")
	}
	var keys []string
	for k := range failed {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		var ts []string
		for _, ms := range failed[k] {
			ts = append(ts, at(ms))
		}
		if len(ts) > 8 {
			ts = append(ts[:8], "…")
		}
		tm("Failed requests", fmt.Sprintf("%s: %d (%s)", k, len(failed[k]), strings.Join(ts, ", ")),
			"A failed list request is no observation at all: it is never counted as the listener being absent or present, it restarts any count of consecutive answers, and the simulated displayed list stays as it was.")
	}
	tm("Answers applied out of order", fmt.Sprint(outOfOrder), "Affects the simulated displayed list only: chtui shows whichever answer arrives last, so an older answer overtaking a newer one makes it briefly stale.")
	tm("Requests in flight across a join or leave", fmt.Sprint(straddled), "Left out of every check: they could truthfully show either state.")
	if len(skews) > 0 {
		tm("Server clock (Date header, 1 s resolution)", fmt.Sprintf("server minus local: %d to %d ms; answers with a non-zero Age header: %d", slices.Min(skews), slices.Max(skews), ages),
			"A non-zero Age, or a Date well behind local time, would point to a cached answer.")
	}
	tm("Thresholds", fmt.Sprintf("grace %s; %d consecutive contrary answers", cfg.Grace, cfg.MinAbsent), "Chosen by the operator, not known properties of the service. A real delay longer than the grace would be reported as a mismatch.")
	tm("Clock", "one process, one monotonic clock for both accounts", "No clock skew between the listener's and the observer's timestamps.")

	// ---- explanations nobody has verified ----
	un := func(what, why, test string) { r.Unverified = append(r.Unverified, [3]string{what, why, test}) }
	if anyMismatch || r.has("absent-audio-unverified") {
		un("The backend does not know about the listener's audio connection.", "Not shown by this data. The list is one endpoint's answer to one account; it says nothing about what the service or Agora's servers have on record.", "Server-side records (the operator's or Agora's), which this tool cannot see.")
		un("The list endpoint lags or caches for longer than the grace period.", "Possible; the grace is a guess.", "Repeat with a longer --stay and --grace and see whether the listener eventually appears.")
		un("The list is partial, paginated or filtered for this observer (blocks, privacy settings, room size).", "Possible; only one observer account and one endpoint were used.", "Repeat with a different observer account, and compare users with num_all in the log.")
		un("The official apps build their list from another source (for example a realtime channel) that does include the listener.", "Possible; this tool only reads get_channel.", "Watch the same test room from an official app while the run is going.")
		un("The join or the diagnostic itself misbehaved (wrong account, wrong room, a bug here).", "Possible.", "Check listener_id, observer_id and room in the log; rerun the mock scenarios.")
	}
	un("Being in get_channel means being shown in the official apps.", "Not tested. This measures get_channel answers; the displayed list here is simulated from them with chtui's rule, and no official app's screen was observed.", "Compare with an official app on the observer account.")
	un("Received bytes mean the room was audible.", "Bytes and decoded levels show audio arrived and was decoded, not what a person heard.", "Have a consenting speaker play a known sound and listen for it.")
	un("Agora's servers list the same people as Clubhouse's.", "Not visible from a client. In Agora's live-broadcast profile other clients are not told about audience members at all.", "Only the service operator can compare the two.")
	if !anyMismatch {
		un("No mismatch here means there is never one.", "This run covers one room, two accounts and a few minutes.", "More runs, at other times and room sizes, in test rooms only.")
	}
	return r
}

// Markdown renders the report.
func (r diagReport) Markdown() string {
	var b strings.Builder
	cell := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "|", "/"), "\n", " ") }
	c := r.Cfg
	fmt.Fprintf(&b, "# chtui diagnostic report\n\n")
	mode := "live"
	if c.Mock {
		mode = "MOCK (simulated API and audio; says nothing about the real service)"
	}
	fmt.Fprintf(&b, "- Mode: %s\n- Started: %s\n- Room: `%s`; listener account %d; observer account %d\n", mode, r.Started, c.Room, r.ListenerID, r.ObserverID)
	fmt.Fprintf(&b, "- Plan: %d stays of %s, %s apart; list refreshed every %s, keep-alive every %s; audio reconnect mid-stay: %v\n", c.Cycles, c.Stay, c.Away, c.PollEvery, c.PingEvery, c.Reconnect)
	fmt.Fprintf(&b, "- Result: %d mismatch, %d inconclusive, %d within timing uncertainty, %d consistent\n\n", r.count(stMismatch), r.count(stUnknown), r.count(stTiming), r.count(stConsistent))
	b.WriteString("Times are seconds since the run started (`ms` in the log). No credentials are logged; other people in the room are only counted.\n\n")
	b.WriteString("Scope: these are measurements of received audio bytes on the listener's connection and of the observer account's get_channel answers. Rows marked \"simulated\" apply chtui's display rule to those answers; nothing here observes the Clubhouse app's own screen.\n\n")

	b.WriteString("## Observations\n\n| Stay | Status | Observation | Evidence | Code |\n|---|---|---|---|---|\n")
	for _, f := range r.Observations {
		stay := "run"
		if f.Phase > 0 {
			stay = fmt.Sprint(f.Phase)
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | `%s` |\n", stay, f.Status, cell(f.Text), cell(f.Evidence), f.Code)
	}
	b.WriteString("\n## Timing uncertainty\n\n| Source | Measured | What it means for the observations |\n|---|---|---|\n")
	for _, t := range r.Timing {
		fmt.Fprintf(&b, "| %s | %s | %s |\n", cell(t[0]), cell(t[1]), cell(t[2]))
	}
	b.WriteString("\n## Unverified explanations\n\nNone of these is established by this run.\n\n| Explanation | Why it is not established | What would test it |\n|---|---|---|\n")
	for _, u := range r.Unverified {
		fmt.Fprintf(&b, "| %s | %s | %s |\n", cell(u[0]), cell(u[1]), cell(u[2]))
	}
	b.WriteString("\nA listener missing from a displayed list does not establish that the service's backend is unaware of the connection.\n")
	return b.String()
}
