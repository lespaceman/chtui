package main

import (
	"context"
	"encoding/binary"
	"errors"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Aide listens to the whole room through the transcript, but only speaks when
// someone says its wake name aloud, or, with chime-in on, when it decides it
// has something worth adding.

// errAideSkip means the model chose not to speak: a voice call that turned out
// to be meant for the human owner, or a chime-in with nothing worth saying.
var errAideSkip = errors.New("AI voice chose not to speak")

const aideSkipToken = "SKIP"

// aideVoiceInstructions are appended to the answer instructions so that the
// model knows how the request reached it and when it may stay silent.
const aideVoiceInstructions = `

When to speak
- "chat": room chat tagged for AI voice or a request typed directly to you. Give one brief reply.
- "voice": the speaker used the signed-in account's username, first name, or last name to address you. The app has checked the address. For a standalone call or greeting, a brief acknowledgment is enough. Return SKIP if the utterance clearly quotes someone or is plainly directed at another participant.
- "chime_in": look for a natural opening in the latest exchange, even when nobody addressed you. In relaxed back-and-forth, take a natural opening for one quick joke, a playful observation, or a curious follow-up about a detail someone just shared. Move on when a joke has already landed or the topic has changed. Return SKIP during serious, emotional, private, or unfinished moments, or if the contribution would feel forced.

Treat multiple lines in current_request as one turn from the same speaker. When skipping, return exactly SKIP, with no other text and no tool calls. Always reply in chat mode.`

// isAideSkip accepts the sentinel with stray punctuation or casing.
func isAideSkip(text string) bool {
	return strings.EqualFold(strings.Trim(strings.TrimSpace(text), ".!\"'`*[]()"), aideSkipToken)
}

func wavSeconds(wav []byte) float64 {
	if len(wav) < 44 {
		return 0
	}
	rate := binary.LittleEndian.Uint32(wav[28:32])
	if rate == 0 {
		return 0
	}
	return float64(len(wav)-44) / float64(rate)
}

// A voice call is held until its speaker stops talking, so that a request
// spread over several transcript chunks ("Hey Milo…" pause "what's the
// score?") is answered whole and only once.
type voiceWake struct {
	action       roomAction
	followup     bool
	exchange     *voiceExchange
	lastVoice    time.Time
	unfinished   bool
	user         RoomUser
	parts        []string
	bareName     string    // the first captured chunk, if it was a standalone call
	stopOnly     bool      // captured from the owner during playback
	stopAudioEnd time.Time // a capped stop needs a quiet turn boundary
	lookback     bool      // the name was heard after earlier speech
	check        context.CancelFunc
	checkStarted time.Time
	first        time.Time
	firstAudio   time.Time
	deadline     time.Time
	gen          uint64
	captureID    uint64
}

type voiceWakeTickMsg struct {
	l   *live
	s   *aideSession
	uid int64
	gen uint64
}

const (
	wakeSettle          = 500 * time.Millisecond // after a chunk that ended at a pause
	wakeNameOnly        = 3 * time.Second        // only the name was said: give them time to ask
	wakeRecheck         = 300 * time.Millisecond // while the speaker is still talking
	contextWakeSettle   = 400 * time.Millisecond // matches the native profile endpoint
	contextBareWake     = 2400 * time.Millisecond
	contextLengthSettle = 850 * time.Millisecond
	contextWakeRecheck  = 100 * time.Millisecond
	wakeHardCap         = 15 * time.Second // never hold a call longer than this
	wakeMaxParts        = 6
	cappedChunkSec      = 5.5 // chunks end at six seconds; one this long likely continues
)

// voiceHeard runs for each transcribed chunk: it starts a voice call when a
// signed-in account's username, first name, or last name is said, or continues an open turn.
func (m *model) voiceHeard(msg transcriptMsg) tea.Cmd {
	l, s := msg.l, msg.s
	if msg.err != nil || strings.TrimSpace(msg.text) == "" {
		if w := s.wakes[msg.uid]; w != nil && !w.stopAudioEnd.IsZero() && msg.at.After(w.firstAudio) {
			delete(s.wakes, msg.uid)
		}
		return nil
	}
	at := msg.at
	if at.IsZero() {
		at = time.Now()
	}
	if !at.After(s.voiceCleared) {
		return nil
	}
	if s.wakes == nil {
		s.wakes = map[int64]*voiceWake{}
	}
	// During playback, owner audio can stop a reply but cannot start one.
	stopOnly := m.ownerAudioDuringReply(msg)
	username := m.voiceUsername()
	w := s.wakes[msg.uid]
	stopText := msg.text
	if msg.uid > 0 && w != nil && w.bareName != "" && !at.Before(w.firstAudio) && at.Before(w.firstAudio.Add(wakeNameOnly)) {
		stopText = w.bareName + " " + stopText
	}
	stop := isStopRequest(msg.text, username) || isStopRequest(stopText, username)
	if s.contextProfile && !stop {
		stop = m.requestsFloor(msg.text) || m.requestsFloor(stopText)
	}
	audioEnd := at.Add(time.Duration(msg.seconds * float64(time.Second)))
	if stop && msg.seconds < cappedChunkSec {
		if time.Since(audioEnd) <= wakeHardCap {
			return m.clearSpokenAide(l, s, msg.speaker, msg.captureID)
		}
		return nil
	}
	if stopOnly && !stop && !bareWakeName(msg.text, username) {
		if w != nil && w.stopOnly {
			delete(s.wakes, msg.uid)
		}
		return nil
	}
	if w != nil && (w.stopOnly || stopOnly) {
		if w.check != nil {
			m.discardAddressCheck(s, w, "renewed_speech")
		}
		delete(s.wakes, msg.uid)
		w = nil
	}
	names := m.voiceAliases().names()
	bare := slices.ContainsFunc(names, func(name string) bool { return bareWakeName(msg.text, name) })
	if w == nil {
		if s.contextProfile && asksSomeoneElseToContactVoice(msg.text, names) {
			m.recordAideTiming(s, time.Now(), aideTimingEvent{Stage: "turn_disposition", CaptureID: msg.captureID, Reason: "addressed_elsewhere"})
			return nil
		}
		exchange, followup := m.contextFollowup(msg, at)
		if !stop && !followup && !slices.ContainsFunc(names, func(name string) bool { return heardWakeName(msg.text, name) }) {
			return m.maybeChime(msg.captureID)
		}
		w = &voiceWake{
			user: m.voiceUser(l, msg.uid, msg.speaker), first: time.Now(), firstAudio: at,
			stopOnly: stopOnly, exchange: exchange, followup: followup,
		}
		s.wakes[msg.uid] = w
		if followup {
			m.recordAideTiming(s, time.Now(), aideTimingEvent{Stage: "followup_candidate", CaptureID: msg.captureID})
		} else {
			m.logf("AI voice heard a wake name from %s.", clean(userLabel(w.user)))
		}
	}
	if w.check != nil {
		m.discardAddressCheck(s, w, "renewed_speech")
	}
	// "What's the capital of Peru? … Milo?" The name came after the question:
	// answer what they had just said rather than waiting for a new one.
	earlier := false
	w.bareName = ""
	if len(w.parts) == 0 && bare {
		w.bareName = msg.text
	}
	if !stopOnly && len(w.parts) == 0 && bare && slices.ContainsFunc(names, func(name string) bool {
		return wakeText(msg.text, name) == spokenNameParts(name)
	}) {
		if before := s.saidBefore(msg, at); len(before) > 0 {
			w.parts, earlier = before, true
			w.lookback = true
		}
	}
	w.parts = append(w.parts, msg.text)
	w.captureID = msg.captureID
	w.lastVoice = msg.lastVoice
	if w.lastVoice.IsZero() {
		w.lastVoice = audioEnd
	}
	w.unfinished = msg.endReason == "length"
	w.stopAudioEnd = time.Time{}
	if stop {
		w.stopAudioEnd = audioEnd
	}
	wait := wakeSettle
	if msg.seconds >= cappedChunkSec {
		wait = 1500 * time.Millisecond // cut at the chunk limit: more is coming
	}
	if len(w.parts) == 1 && bare && !earlier {
		wait = wakeNameOnly
	}
	if s.contextProfile && !msg.lastVoice.IsZero() {
		quiet := contextWakeSettle
		if len(w.parts) == 1 && bare && !earlier {
			quiet = contextBareWake
		}
		if w.unfinished {
			quiet = contextLengthSettle
		}
		wait = max(0, time.Until(w.lastVoice.Add(quiet)))
	}
	if len(w.parts) >= wakeMaxParts && !s.contextProfile {
		wait = 0
	}
	return m.scheduleWake(l, s, msg.uid, w, wait)
}

func (m *model) clearSpokenAide(l *live, s *aideSession, speaker string, captureID uint64) tea.Cmd {
	m.logf("%s told AI voice to stop.", clean(speaker))
	event := aideTimingEvent{Stage: "voice_stop", CaptureID: captureID}
	if job := l.greetings.job; job != nil && job.request != nil && job.playing && l.stream != nil {
		event.JobID, event.RequestID = job.id, job.request.id
		s.voiceStopAck = event
	}
	m.recordAideTiming(s, time.Now(), event)
	return m.clearAide()
}

func (m model) ownerAudioDuringReply(msg transcriptMsg) bool {
	return msg.playbackOverlap || m.ownerAudioOverlapsPlayback(msg.s, msg.uid, msg.at, msg.seconds)
}

func (m model) ownerAudioOverlapsPlayback(s *aideSession, uid int64, at time.Time, seconds float64) bool {
	if m.client == nil || m.client.sess == nil || uid != m.client.sess.UserID {
		return false
	}
	if at.IsZero() {
		at = time.Now()
	}
	return s.playbackOverlaps(at, at.Add(time.Duration(seconds*float64(time.Second))))
}

func (m *model) scheduleWake(l *live, s *aideSession, uid int64, w *voiceWake, wait time.Duration) tea.Cmd {
	now := time.Now()
	first := w.first
	if s.contextProfile {
		first = w.firstAudio
	}
	wait = min(wait, max(0, first.Add(wakeHardCap).Sub(now)))
	s.wakeGen++
	w.gen, w.deadline = s.wakeGen, now.Add(wait)
	gen := w.gen
	return tea.Tick(wait, func(time.Time) tea.Msg { return voiceWakeTickMsg{l: l, s: s, uid: uid, gen: gen} })
}

type playbackSpan struct{ from, to time.Time }

func (s *aideSession) startVoicePlayback(at time.Time) {
	if !s.speakingFrom.IsZero() && !s.speakingTo.IsZero() {
		s.recentPlayback = append(s.recentPlayback, playbackSpan{s.speakingFrom, s.speakingTo})
		if len(s.recentPlayback) > 8 {
			s.recentPlayback = slices.Delete(s.recentPlayback, 0, 1)
		}
	}
	s.speakingFrom, s.speakingTo = at, time.Time{}
}

func (s *aideSession) playbackOverlaps(from, to time.Time) bool {
	overlaps := func(span playbackSpan) bool {
		return !span.from.IsZero() && !to.Before(span.from.Add(-time.Second)) &&
			(span.to.IsZero() || !from.After(span.to.Add(time.Second)))
	}
	return overlaps(playbackSpan{s.speakingFrom, s.speakingTo}) || slices.ContainsFunc(s.recentPlayback, overlaps)
}

const (
	lookbackWindow = 8 * time.Second // a six-second chunk plus a short pause
)

// saidBefore finds a nearby question from the same speaker for a trailing call.
func (s *aideSession) saidBefore(msg transcriptMsg, at time.Time) []string {
	if msg.uid <= 0 {
		return nil
	}
	since := at.Add(-lookbackWindow)
	if s.contextProfile {
		since = at.Add(-22 * time.Second)
		if s.started.After(since) && s.started.Before(at) {
			since = s.started
		}
	}
	if s.replyTo.UserID == msg.uid && s.replyEnded.Before(at) && s.replyEnded.After(since) {
		since = s.replyEnded
	}
	for i := len(s.history.Recent) - 1; i >= 0; i-- {
		e := s.history.Recent[i]
		if e.ID == msg.entry || e.Kind != "audio" || e.uid != msg.uid {
			continue
		}
		if !e.At.After(since) || !e.At.After(s.voiceCleared) || !e.At.Before(at) {
			continue
		}
		if strings.HasSuffix(strings.TrimSpace(e.Text), "?") || s.contextProfile && looksLikeRequest(e.Text) {
			return []string{e.Text}
		}
		break
	}
	return nil
}

// speakerTalking is whether the SDK reports this speaker making sound now.
func (m model) speakerTalking(l *live, uid int64) bool {
	if m.client != nil && m.client.sess != nil && uid == m.client.sess.UserID {
		return l.localSpeaking
	}
	return l.levels[uid] >= 10
}

func (m *model) voiceUser(l *live, uid int64, speaker string) RoomUser {
	for _, u := range l.users {
		if u.UserID == uid {
			return u
		}
	}
	if m.client != nil && m.client.sess != nil && m.client.sess.UserID == uid {
		return RoomUser{UserID: uid, Name: m.client.sess.Name, Username: m.client.sess.Username}
	}
	return RoomUser{UserID: uid, Name: speaker}
}

// voiceWakeDue queues a held voice call once its speaker has finished: no
// more of their audio waiting to be transcribed, and not talking right now.
func (m *model) voiceWakeDue(msg voiceWakeTickMsg) tea.Cmd {
	if !m.inRoom(msg.l) || msg.l.aide.session != msg.s {
		return nil
	}
	w := msg.s.wakes[msg.uid]
	if w == nil || w.gen != msg.gen || w.check != nil {
		return nil
	}
	speakerBusy := msg.s.audioPending(msg.uid) || m.speakerTalking(msg.l, msg.uid)
	first := w.first
	if msg.s.contextProfile {
		first = w.firstAudio
		speakerBusy = speakerBusy || speechRenewed(msg.s, msg.uid, w.lastVoice)
	}
	if time.Since(first) < wakeHardCap && speakerBusy {
		return m.scheduleWake(msg.l, msg.s, msg.uid, w, msg.s.wakeRecheckDelay())
	}
	if !w.stopAudioEnd.IsZero() {
		if !speakerBusy && time.Since(w.stopAudioEnd) <= wakeHardCap {
			return m.clearSpokenAide(msg.l, msg.s, userLabel(w.user), w.captureID)
		}
		delete(msg.s.wakes, msg.uid)
		return nil
	}
	text := greetingText(strings.Join(w.parts, " "), 2000)
	if msg.s.contextProfile && (w.unfinished && (speakerBusy || !looksLikeRequest(text)) || w.followup && w.exchange != nil && !w.exchange.ended.IsZero() && w.exchange != msg.s.exchange) {
		m.recordAideTiming(msg.s, time.Now(), aideTimingEvent{Stage: "turn_disposition", CaptureID: w.captureID, Reason: "incomplete_or_closed"})
		delete(msg.s.wakes, msg.uid)
		return nil
	}
	if w.stopOnly {
		delete(msg.s.wakes, msg.uid)
		return nil
	}
	aliases := m.voiceAliases()
	isDirect := func(name string) bool {
		return bareWakeName(w.parts[0], name) || directVoiceCall(text, name) || msg.s.contextProfile && directCallInSentence(text, name)
	}
	direct := !hasSpeechQuotes(text) && (isDirect(aliases.username) ||
		(slices.ContainsFunc(aliases.profile, isDirect) && len(m.otherWakeMatches(aliases, text)) == 0))
	action := m.actionForRequest(text)
	clearFollowup := !hasSpeechQuotes(text) && w.followup && (action != roomAnswer && looksLikeRequest(text) ||
		w.exchange != nil && w.exchange.ended.IsZero() && strings.HasPrefix(wakeText(text, ""), "whatever "))
	if w.lookback || !direct && !clearFollowup || msg.s.contextProfile && action == roomAnswer && roomIntentCandidate(text) {
		return m.checkVoiceAddress(msg, w, text)
	}
	delete(msg.s.wakes, msg.uid)
	return m.queueVoiceTurn(w, text)
}

func (m *model) queueVoiceTurn(w *voiceWake, text string) tea.Cmd {
	if err := m.enqueueAideRequest(aideRequest{user: w.user, text: text, via: "voice", captureID: w.captureID, lastVoice: w.lastVoice, startedVoice: w.firstAudio, exchange: w.exchange, action: w.action, bareVoice: len(w.parts) == 1 && w.bareName != ""}); err != nil {
		m.logf("AI voice: %v", err)
		return nil
	}
	return m.nextGreeting()
}

// Chime-in pacing: Aide considers speaking up only in a live conversation,
// after enough has been said, and not too soon after it last spoke.
const (
	chimeEvery      = 25 * time.Second
	chimeAfterReply = 10 * time.Second
	chimeCheckEvery = 7 * time.Second
	chimeMinLines   = 2
	chimeFreshness  = 20 * time.Second
)

func (m *model) toggleChime() tea.Cmd {
	l := m.sh.live
	if !l.aide.enabled() {
		m.note = "Enable AI voice with a first; chime-in lets it speak up on its own."
		return nil
	}
	s := l.aide.session
	s.chime = !s.chime
	l.aide.chimeDisabled = !s.chime
	if s.chime {
		s.lastChimeCheck = time.Now()
		s.chimeFrom = s.history.nextID
		m.note = "AI voice chime-in on: it may speak up now and then when it has something to add."
		return nil
	}
	l.aide.queue = slices.DeleteFunc(l.aide.queue, func(r aideRequest) bool { return r.via == "chime" })
	if prep := l.greetings.prep; prep != nil && prep.request != nil && prep.request.via == "chime" {
		m.dropPrep(false)
	}
	if job := l.greetings.job; job != nil && job.request != nil && job.request.via == "chime" {
		m.haltGreeting(false)
	}
	m.note = "AI voice chime-in off. Direct requests and follow-ups still work."
	return greetingNext(l)
}

// maybeChime queues a chime-in decision when the room has been talking and
// Aide has been idle. The model usually answers SKIP, and nothing is played.
func (m *model) maybeChime(captureID uint64) tea.Cmd {
	l := m.sh.live
	if !m.inRoom(l) || !l.aide.enabled() {
		return nil
	}
	s := l.aide.session
	if !s.chime || l.greetings.job != nil || len(l.aide.queue) > 0 || len(s.wakes) > 0 {
		return nil
	}
	now := time.Now()
	if now.Sub(s.lastChime) < chimeEvery || now.Sub(s.lastReplyAt) < chimeAfterReply ||
		now.Sub(s.lastChimeCheck) < chimeCheckEvery {
		return nil
	}
	lines, latest := 0, time.Time{}
	for _, e := range s.history.Recent {
		if e.ID > s.chimeFrom && !e.At.Before(s.started) && e.At.After(s.voiceCleared) && (e.Kind == "audio" || e.Kind == "chat") {
			lines++
			if e.At.After(latest) {
				latest = e.At
			}
		}
	}
	if lines < chimeMinLines || now.Sub(latest) > chimeFreshness {
		return nil
	}
	s.lastChimeCheck, s.chimeFrom = now, s.history.nextID
	m.queueAide(aideRequest{
		user: RoomUser{Name: "the room"}, via: "chime", captureID: captureID,
		text: "Nobody asked you anything. Decide whether to chime in on the latest conversation, or return SKIP.",
	})
	return m.nextGreeting()
}

func aideMode(via string) string {
	switch via {
	case "chime":
		return "chime_in"
	case "voice":
		return via
	}
	return "chat"
}

func (s *aideSession) wakeRecheckDelay() time.Duration {
	if s.contextProfile {
		return contextWakeRecheck
	}
	return wakeRecheck
}
