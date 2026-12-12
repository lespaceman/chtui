package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

// Aide's queue. One reply plays at a time, but the next one is prepared while
// the current one plays, several things from the same person become one
// request, and requests that waited too long are dropped instead of answered
// out of context.

const (
	aideVoiceMaxAge = 15 * time.Second
	aideBareMaxAge  = 6 * time.Second
	aideMaxWaiting  = 20
	aideMaxAge      = 2 * time.Minute // a request still unanswered after this is stale
	aideChimeMaxAge = 20 * time.Second
	aideMergedLimit = 4000            // characters in one merged request
	aideFoldWindow  = 5 * time.Second // an answer older than this is finished, not restarted
)

func (r aideRequest) expiresAt() time.Time {
	if !r.voiceDeadline.IsZero() {
		return r.voiceDeadline
	}
	if r.via == "chime" {
		return r.queuedAt.Add(aideChimeMaxAge)
	}
	return r.queuedAt.Add(aideMaxAge)
}

// sameAsker compares by user id, or by name when the id is unknown.
func sameAsker(a, b RoomUser) bool {
	if a.UserID > 0 || b.UserID > 0 {
		return a.UserID == b.UserID
	}
	return a.Name != "" && a.Name == b.Name
}

// viaRank orders how a request reached Aide: the strongest wins when merging,
// so a typed or tagged question can never be skipped as a mere voice hint.
func viaRank(via string) int {
	switch via {
	case "local":
		return 5
	case "chat":
		return 4
	case "voice":
		return 3
	}
	return 1 // chime
}

// mergeRequests folds b, said after a, into one request answered together.
func mergeRequests(a, b aideRequest) aideRequest {
	a.text = strings.TrimSpace(a.text + "\n" + b.text)
	if utf8.RuneCountInString(a.text) > aideMergedLimit {
		a.text = string([]rune(a.text)[utf8.RuneCountInString(a.text)-aideMergedLimit:])
	}
	if viaRank(b.via) > viaRank(a.via) {
		a.via = b.via
	}
	if b.captureID != 0 {
		a.captureID = b.captureID
	}
	a.parts += max(b.parts, 1)
	if b.contextProfile {
		a.revision, a.thread = a.revision+1, b.thread
		a.bareVoice = a.bareVoice && b.bareVoice
		a.quickReply = ""
		if !b.lastVoice.IsZero() {
			a.lastVoice = b.lastVoice
		}
		if b.action != roomAnswer {
			a.action = b.action
		}
		if b.exchange != nil {
			a.exchange = b.exchange
		}
	}
	return a
}

// queueAide adds a request, merging it with anything the same person already
// has waiting or still being prepared. A reply already playing is left alone.
func (m *model) queueAide(req aideRequest) {
	l := m.sh.live
	if req.queuedAt.IsZero() {
		req.queuedAt = time.Now()
	}
	req.id = l.aide.session.nextTimingID()
	req.parts = max(req.parts, 1)
	if s := l.aide.session; s.contextProfile {
		if req.via == "voice" && !req.lastVoice.IsZero() {
			age := aideVoiceMaxAge
			if req.bareVoice {
				age = aideBareMaxAge
			}
			req.voiceDeadline = req.lastVoice.Add(age)
			if m.queueRequestExpired(req, req.queuedAt) {
				return
			}
		}
		if req.bareVoice && s.redundantBareCall(l, req) {
			m.recordAideRequest(req, req.queuedAt, aideTimingEvent{Stage: "turn_disposition", Reason: "redundant_call"})
			return
		}
		if !req.bareVoice {
			if req.via != "chime" {
				m.dropPendingBareCalls(req.user)
			}
		}
		m.routeContextRequest(&req)
	}
	m.recordAideRequest(req, req.queuedAt, aideTimingEvent{Stage: "request_commit"})
	// A real request makes any pending chime-in pointless.
	if req.via != "chime" {
		l.aide.queue = slices.DeleteFunc(l.aide.queue, func(r aideRequest) bool { return r.via == "chime" })
		if p := l.greetings.prep; p != nil && p.request != nil && p.request.via == "chime" {
			m.dropPrep(false)
		}
		if j := l.greetings.job; j != nil && j.request != nil && j.request.via == "chime" {
			if !j.playing {
				m.haltGreeting(false)
			} else if l.stream != nil {
				l.stream.StopWaitingGreeting(j.id)
			}
		}
		// Prepared but not yet playing: restart with everything they asked.
		for _, job := range []*greetingJob{l.greetings.job, l.greetings.prep} {
			if job == nil || job.request == nil || job.request.via == "chime" ||
				!sameAsker(job.request.user, req.user) || !canFoldContext(*job.request, req) {
				continue
			}
			mayRevise := voiceAmends(*job.request, req.startedVoice)
			if job.playing && (!mayRevise || !job.startedAt.IsZero() || l.stream == nil) {
				continue
			}
			// Restarting every time they speak again would mean never
			// answering someone who keeps talking. Past the window the
			// answer under way is finished, and the new message waits.
			if time.Since(job.request.queuedAt) > aideFoldWindow && !mayRevise {
				continue
			}
			if job.playing {
				base := job.request
				if job.replacement != nil {
					base = job.replacement
				}
				merged := mergeRequests(*base, req)
				job.replacement = &merged
				m.recordAideRequest(merged, req.queuedAt, aideTimingEvent{Stage: "request_merge", MergedID: req.id, Reason: "waiting_revision"})
				l.stream.StopWaitingGreeting(job.id)
				return
			}
			merged := mergeRequests(*job.request, req)
			m.recordAideRequest(merged, req.queuedAt, aideTimingEvent{Stage: "request_merge", MergedID: req.id})
			if job == l.greetings.job {
				m.haltGreeting(false)
			} else {
				m.dropPrep(false)
			}
			l.aide.queue = append([]aideRequest{merged}, l.aide.queue...)
			m.logf("AI voice is folding %s's new message into one answer.", clean(req.user.Name))
			return
		}
		for i, q := range l.aide.queue {
			if q.via != "chime" && sameAsker(q.user, req.user) && canFoldContext(q, req) {
				l.aide.queue[i] = mergeRequests(q, req)
				m.recordAideRequest(l.aide.queue[i], req.queuedAt, aideTimingEvent{Stage: "request_merge", MergedID: req.id})
				m.logf("AI voice merged another message from %s (%d in one answer).", clean(req.user.Name), l.aide.queue[i].parts)
				return
			}
		}
	}
	l.aide.queue = append(l.aide.queue, req)
	if req.via != "chime" {
		m.logf("AI voice queued a request from %s.", clean(req.user.Name))
	}
}

func (m *model) queueRequestExpired(req aideRequest, now time.Time) bool {
	if now.Before(req.expiresAt()) {
		return false
	}
	m.recordAideRequest(req, now, aideTimingEvent{Stage: "expiry", Reason: "queue"})
	if req.via != "chime" {
		m.logf("AI voice dropped %s's request: it waited %s and the moment has passed.", clean(req.user.Name), now.Sub(req.queuedAt).Round(time.Second))
	}
	return true
}

// Check deadlines even when another reply is playing or playback is muted.
func (m *model) expireWaitingAide() {
	l := m.sh.live
	now := time.Now()
	l.aide.queue = slices.DeleteFunc(l.aide.queue, func(req aideRequest) bool { return m.queueRequestExpired(req, now) })
	if job := l.greetings.prep; job != nil && job.result != nil && !now.Before(job.request.expiresAt()) {
		m.recordAideRequest(*job.request, now, aideTimingEvent{Stage: "expiry", Reason: "prepared", JobID: job.id})
		m.dropPrep(false)
	}
}

// popAide takes the next request that is still fresh.
func (m *model) popAide() (aideRequest, bool) {
	l := m.sh.live
	for len(l.aide.queue) > 0 {
		req := l.aide.queue[0]
		l.aide.queue = l.aide.queue[1:]
		if !m.queueRequestExpired(req, time.Now()) {
			return req, true
		}
	}
	return aideRequest{}, false
}

// startAideJob begins preparing a reply (research, then voice) in the
// background. It does not play anything.
func (m *model) startAideJob(req aideRequest) (*greetingJob, tea.Cmd) {
	l := m.sh.live
	g := &l.greetings
	req.history = l.aide.session.history.snapshot()
	if l.aide.session.contextProfile {
		m.prepareContextRequest(&req)
	}
	if m.client != nil && m.client.sess != nil {
		req.ownerName, req.ownerUsername = m.client.sess.Name, m.client.sess.Username
	}
	// Chat requests are already in history as chat; local ones are not.
	if req.via == "local" {
		l.aide.session.history.add("request", userLabel(req.user), req.text, time.Now())
	}
	g.nextID++
	now := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), min(90*time.Second, time.Until(req.expiresAt())))
	job := &greetingJob{id: fmt.Sprint(g.nextID), user: req.user, cancel: cancel, request: &req}
	m.recordAideRequest(req, now, aideTimingEvent{Stage: "preparation_dispatch", JobID: job.id})
	ai := m.greeter
	return job, func() tea.Msg {
		defer cancel()
		audio, reply, err := ai.answer(ctx, req)
		return greetingReadyMsg{l: l, job: job, audio: audio, text: reply.Text, reply: &reply, err: err, at: time.Now()}
	}
}

// prepareNextAide starts the next queued reply while another one is busy, so
// it is ready the moment the current reply ends.
func (m *model) prepareNextAide() tea.Cmd {
	l := m.sh.live
	g := &l.greetings
	if !l.aide.enabled() || g.prep != nil || g.job == nil || !m.voiceReady() {
		return nil
	}
	if len(l.aide.queue) > 0 && (l.aide.queue[0].action == roomRead || l.aide.queue[0].action == roomContinue) {
		// A readout page is selected only after the preceding playback commits its cursor.
		return nil
	}
	req, ok := m.popAide()
	if !ok {
		return nil
	}
	job, cmd := m.startAideJob(req)
	g.prep = job
	return cmd
}

// dropPrep cancels the prepared reply, putting its request back when asked.
func (m *model) dropPrep(requeue bool) {
	l := m.sh.live
	if l == nil || l.greetings.prep == nil {
		return
	}
	p := l.greetings.prep
	l.greetings.prep = nil
	p.cancel()
	if requeue && p.request != nil {
		l.aide.queue = append([]aideRequest{*p.request}, l.aide.queue...)
	}
}

// voiceReady is whether Aide may speak at all right now.
func (m model) voiceReady() bool {
	l := m.sh.live
	return l.onStage && l.joined && l.state == "connected" && !l.muted && !l.held && !l.promoting
}

// clearAide stops Aide's current reply and forgets everything waiting:
// queued requests, the prepared reply, and voice calls still being heard.
func (m *model) clearAide() tea.Cmd {
	l := m.sh.live
	if !l.aide.enabled() {
		m.note = "AI voice is off; nothing to clear."
		return nil
	}
	s := l.aide.session
	m.expireWaitingAide()
	n := len(l.aide.queue) + len(s.wakes)
	if l.greetings.prep != nil {
		n++
	}
	stopped := false
	if job := l.greetings.job; job != nil && job.request != nil {
		stopped = true
		m.haltGreeting(false)
	}
	m.dropPrep(false)
	l.aide.queue = nil
	m.discardVoiceChecks(s, "stop")
	clear(s.wakes)
	s.voiceCleared = time.Now()
	s.replyTo, s.replyEnded = RoomUser{}, time.Time{}
	s.invalidateExchange()
	s.readout = nil
	s.chimeFrom = s.history.nextID
	switch {
	case stopped && n > 0:
		m.note = fmt.Sprintf("AI voice stopped and cleared %d waiting.", n)
	case stopped:
		m.note = "AI voice stopped."
	case n > 0:
		m.note = fmt.Sprintf("Cleared %d waiting for AI voice.", n)
	default:
		m.note = "AI voice had nothing waiting."
	}
	return greetingNext(l)
}

// aideTiming says where a reply's time went, for the room log.
func aideTiming(job *greetingJob, started time.Time) string {
	if job.request == nil || job.request.queuedAt.IsZero() || job.reply == nil {
		return ""
	}
	total := started.Sub(job.request.queuedAt)
	parts := []string{fmt.Sprintf("think %.1fs", job.reply.think.Seconds()), fmt.Sprintf("voice %.1fs", job.reply.voice.Seconds())}
	if !job.readyAt.IsZero() {
		if wait := started.Sub(job.readyAt); wait >= 300*time.Millisecond {
			parts = append(parts, fmt.Sprintf("waited %.1fs for its turn", wait.Seconds()))
		}
	}
	return fmt.Sprintf(" (%.1fs: %s)", total.Seconds(), strings.Join(parts, ", "))
}
