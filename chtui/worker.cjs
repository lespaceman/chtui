// Audio worker for chtui. Embedded in the Go binary; not run directly.
//
// Runs inside Clubdeck's Electron binary (as plain Node) so it can load the
// Agora native SDK that ships with Clubdeck. Two modes:
//   devices  print the audio input and output devices as one JSON line and exit
//   stream   join the Agora channel, as a speaker publishing one input device
//            or as a listener, and report who is talking
//
// Events go to stdout as lines starting with "@@" followed by JSON.
// Commands come in on stdin, one per line: mute, unmute, stop, device <name>,
// output <name>, role audience, listen on|off, greeting <json>, greeting-stop,
// greeting-stop-waiting <id>,
// transcript <session id>|off.

const cfg = JSON.parse(process.env.CHTUI_WORKER_CFG);
const agora = require(cfg.addon);
const fs = require('fs');
const path = require('path');

const out = (type, data = {}) => process.stdout.write('@@' + JSON.stringify({ type, ...data }) + '\n');
const STATES = { 1: 'disconnected', 2: 'connecting', 3: 'connected', 4: 'reconnecting', 5: 'failed' };

const engine = new agora.NodeRtcEngine();
const rc = engine.initialize(cfg.appId, 0xffffffff, { filePath: cfg.logFile, fileSize: 2048, level: 1 });
if (rc !== 0) { out('fatal', { message: `Agora SDK failed to start (code ${rc})` }); process.exit(1); }

// While a device is the Mac's default the SDK lists it as "default (Name)".
// Devices are remembered by name, so that wrapper is dropped: a name must not
// change because something else became the default.
const plain = (name) => { const m = /^default \((.*)\)$/.exec(name); return m ? m[1] : name; };

if (cfg.mode === 'devices') {
  const names = (devs) => [...new Set(devs.map((d) => plain(d.devicename)))].map((name) => ({ name }));
  out('devices', { devices: names(engine.getAudioRecordingDevices()), outputs: names(engine.getAudioPlaybackDevices()) });
  try { engine.release(); } catch (e) {}
  process.exit(0);
}

let local = {};
let leaving = null;

// ---------- devices ----------
//
// Exactly one input is captured and one output plays the room. Both are kept by
// name and reconciled against what the SDK is really using, because the SDK
// cannot be trusted to say: setting a device returns success even for an id
// that does not exist, takes effect a moment later, and the device ids change
// when something is plugged back in. The SDK also moves to the Mac's default
// by itself when a device goes away. So every switch is read back and retried,
// and the check runs again every few seconds and whenever a device comes or goes.
//
// While a chosen device is missing, nothing else stands in for it:
//   input   we send silence rather than whatever the Mac's default input is
//           (which could be an open microphone);
//   output  while publishing, the room is not played at all, because the Mac's
//           default output may feed the loopback device that is on air.
// Both come back by themselves when the device does.
const speaker = cfg.role !== 'audience';
const voiceOnly = cfg.voiceOnly === true;
let publishing = speaker;
let muted = !!cfg.muted;
let listen = cfg.listen !== false;
let greeting = null;
let connected = false;
// Direct context replies take the floor as soon as the audio is ready.
// Other Aide replies wait for a quiet gap and expire if the room stays busy.
// Greetings and the legacy Aide gate accept a shorter gap after BUSY_AFTER_MS
// and start after MAX_WAIT_MS. Faint voices and noise do not hold either back.
const QUIET_MS = 500;
const CONTEXT_QUIET_MS = 300;
const CONTEXT_BARGE_MS = 450;
const CONTEXT_BARGE_GAP_MS = 350;
const CONTEXT_TAKE_FLOOR_MS = 900;
const contextProfile = process.env.CHTUI_AIDE_PROFILE === 'context';
const BUSY_QUIET_MS = 250;   // the gap accepted after waiting BUSY_AFTER_MS
const BUSY_AFTER_MS = 1000;
const MAX_WAIT_MS = 1500;
const AIDE_FLOOR_WAIT_MS = { direct: 8000, chime: 2000 };
// Barge-in: once Aide is speaking, only sustained, clearly audible speech
// pauses it. Faint voices, coughs and short interjections are talked over.
const BARGE_LEVEL = 40;    // remote volume, 0-255 (~16%); quieter speakers never pause Aide
const BARGE_MS = 4000;     // continuous speech needed before Aide yields
const BARGE_GAP_MS = 500;  // a silence longer than this restarts the count
let lastHumanAt = Date.now(); // last clearly audible speech
let talkStart = 0, talkLast = 0;
let talkUID = null;
let voiceTurnTimer = null;
let captureSession = '';
let captureActive = false;
let localCapture = false;
const transcriptPlugin = 'chtui-transcript';
let captureAvailable = false;
try {
  captureAvailable = !!cfg.transcriptPlugin &&
    engine.registerPlugin({ id: transcriptPlugin, path: cfg.transcriptPlugin }) === 0 &&
    engine.enablePlugin(transcriptPlugin, true) === 0 &&
    engine.initializePluginManager() === 0;
} catch {}

function captureCommand(command) {
  if (engine.setPluginParameter(transcriptPlugin, command) !== 0) {
    throw new Error('transcript control failed');
  }
}

function captureFailed() {
  if (captureSession) out('transcript-state', { id: captureSession, on: false });
  if (captureAvailable) {
    try { captureCommand('off'); } catch {}
  }
  captureActive = localCapture = false;
  captureSession = '';
}

function syncCapture() {
  if (!captureSession || !captureAvailable) return;
  const active = connected && !leaving;
  // The record callback is separate from the mixer. Keep it open for a
  // spoken stop during a Aide reply, which has no local playout.
  const greetingPlaying = greeting && greeting.phase === 'playing' && !greeting.kind;
  const local = active && publishing && !muted && !kinds.input.lost &&
    kinds.input.on === kinds.input.want && !greetingPlaying;
  try {
    const changed = active !== captureActive;
    if (changed) {
      captureCommand(active ? (contextProfile ? 'on:fast' : 'on') : 'off');
      captureActive = active;
      localCapture = false;
    }
    if (local !== localCapture) {
      captureCommand(local ? 'local:on' : 'local:off');
      localCapture = local;
    }
    if (changed && active) out('transcript-state', { id: captureSession, on: true });
  } catch { captureFailed(); }
}

function setTranscript(session) {
  if (captureActive) {
    try { captureCommand('off'); } catch { captureFailed(); }
  }
  captureActive = localCapture = false;
  captureSession = session;
  if (!session) return;
  if (!captureAvailable) return captureFailed();
  syncCapture();
}

setInterval(() => {
  if (!captureActive) return;
  try {
    if (contextProfile && !process.stdout.writableNeedDrain) {
      const activity = engine.getPluginParameter(transcriptPlugin, 'activity');
      for (const speaker of activity ? JSON.parse(activity) : []) {
        out('transcript-activity', { id: captureSession, uid: speaker.uid || cfg.uid, last_voice_ms: speaker.last_voice_ms });
      }
    }
    for (let i = 0; i < 4 && !process.stdout.writableNeedDrain; i++) {
      const raw = engine.getPluginParameter(transcriptPlugin, 'drain');
      if (!raw) break;
      const chunk = JSON.parse(raw);
      if (chunk.gap) out('transcript-gap', { id: captureSession });
      else out('transcript-audio', {
        id: captureSession, uid: chunk.uid || cfg.uid, started_ms: chunk.started_ms, data: chunk.data,
        last_voice_ms: chunk.last_voice_ms, segment_sequence: chunk.segment_sequence, end_reason: chunk.end_reason,
      });
    }
  } catch { captureFailed(); }
}, contextProfile ? 100 : 250);

function finishGreeting(error = '', stop = true, why = '') {
  const current = greeting;
  if (!current) return;
  greeting = null;
  clearTimeout(current.timer);
  clearTimeout(current.expiry);
  clearTimeout(voiceTurnTimer);
  if (stop && current.phase !== 'waiting') {
    let stopped = false;
    try { stopped = engine.stopAudioMixing() === 0; } catch {}
    if (!stopped) {
      // Try to silence the published mix even when the SDK rejects the stop.
      try { engine.adjustAudioMixingPublishVolume(0); } catch {}
      error = 'The audio SDK could not stop voice playback.';
    }
  }
  try { fs.unlinkSync(current.file); } catch {}
  out(error ? 'greeting-error' : 'greeting-ended', {
    id: current.id, message: error, completed: !stop && !error, why, at_ms: Date.now(),
  });
  syncCapture();
}

function voiceTimer() {
  greeting.activeAt = Date.now();
  greeting.timer = setTimeout(() => finishGreeting('Voice playback timed out.'), greeting.remaining);
}
function expireVoiceStart() {
  const why = greeting.startDeadline === greeting.expires_ms ? 'freshness' : 'floor';
  finishGreeting('Voice reply expired before playback.', false, why);
}
function settleVoiceTurn() {
  clearTimeout(voiceTurnTimer);
  if (!greeting || greeting.phase === 'playing') return;
  const now = Date.now();
  const waiting = greeting.phase === 'waiting';
  const waited = waiting ? now - greeting.waitingSince : 0;
  if (waiting && now >= greeting.startDeadline) return expireVoiceStart();
  if (!waiting && greeting.context_profile && now >= greeting.yieldDeadline) {
    return finishGreeting('', true, 'floor_taken');
  }
  const busy = !greeting.strictFloor && waited >= BUSY_AFTER_MS;
  const quiet = waiting && greeting.context_profile ? CONTEXT_QUIET_MS : QUIET_MS;
  let delay = greeting.holdFloor ? 0 : (busy ? Math.min(BUSY_QUIET_MS, quiet) : quiet) - (now - lastHumanAt);
  if (waiting) {
    if (!greeting.strictFloor) delay = Math.min(delay, MAX_WAIT_MS - waited);
    delay = Math.min(delay, greeting.startDeadline - now);
  } else if (greeting.context_profile) {
    delay = Math.min(delay, greeting.yieldDeadline - now);
  }
  if (delay > 0) { voiceTurnTimer = setTimeout(settleVoiceTurn, delay); return; }
  try {
    if (greeting.phase === 'paused') {
      greeting.phase = 'playing';
      syncCapture();
      if (engine.resumeAudioMixing() !== 0) return finishGreeting('Could not resume voice playback.');
      voiceTimer();
      out('greeting-resumed', { id: greeting.id });
      return;
    }
    greeting.phase = 'playing';
    // Speech already going on counts toward barge-in only from here.
    talkStart = talkLast = now;
    talkUID = null;
    syncCapture();
    // Disable local playout to avoid feedback. Debate workers replace mic audio.
    if (Date.now() >= greeting.startDeadline) return expireVoiceStart();
    const rc = engine.startAudioMixing(greeting.file, false, voiceOnly, 1, 0);
    if (rc !== 0) return finishGreeting(`Could not start voice greeting (code ${rc}).`);
    if (engine.adjustAudioMixingPlayoutVolume(0) !== 0 || engine.adjustAudioMixingPublishVolume(100) !== 0) {
      return finishGreeting('Could not configure voice greeting volume.');
    }
    voiceTimer();
  } catch (e) { finishGreeting('The audio SDK could not play the voice greeting.'); }
}

function humanSpeaking(loud, uid) {
  const now = Date.now();
  const context = greeting?.context_profile;
  if (loud) {
    lastHumanAt = now;
    const gap = context ? CONTEXT_BARGE_GAP_MS : BARGE_GAP_MS;
    if (!talkStart || now - talkLast > gap || (context && talkUID !== uid)) talkStart = now;
    talkUID = uid;
    talkLast = now;
  }
  if (greeting?.holdFloor) return;
  if (context && greeting.phase === 'paused' && loud &&
      uid === greeting.interruptUID && now - talkStart >= CONTEXT_TAKE_FLOOR_MS) {
    return finishGreeting('', true, 'floor_taken');
  }
  if (greeting && greeting.phase === 'playing' && loud && now - talkStart >= (context ? CONTEXT_BARGE_MS : BARGE_MS)) {
    greeting.yieldDeadline = now + 2000;
    greeting.interruptUID = uid;
    greeting.phase = 'paused';
    greeting.remaining = Math.max(1, greeting.remaining - (Date.now() - greeting.activeAt));
    clearTimeout(greeting.timer);
    try {
      if (engine.pauseAudioMixing() !== 0) return finishGreeting('Could not pause voice playback for a speaker.');
    } catch { return finishGreeting('Could not pause voice playback for a speaker.'); }
    out('greeting-paused', { id: greeting.id, at_ms: now });
    syncCapture();
  }
  settleVoiceTurn();
}

function playGreeting(data) {
  const request = JSON.parse(data);
  if (typeof request.id !== 'string' || typeof request.file !== 'string') return;
  if (greeting || !connected || !publishing || muted || kinds.input.lost || leaving) {
    try { fs.unlinkSync(request.file); } catch {}
    out('greeting-error', { id: request.id, message: 'Voice greetings need an active, unmuted stage connection.' });
    return;
  }
  const timeout = Number.isFinite(request.timeout_ms) ? Math.min(Math.max(request.timeout_ms, 22000), 52000) : 22000;
  const isAide = request.kind === 'direct' || request.kind === 'chime';
  if (isAide && !Number.isFinite(request.expires_ms)) {
    try { fs.unlinkSync(request.file); } catch {}
    out('greeting-error', { id: request.id, message: 'Voice reply has no expiry.' });
    return;
  }
  const waitingSince = Date.now();
  const holdFloor = request.context_profile && request.kind === 'direct' && !request.legacy_floor;
  const strictFloor = isAide && !request.legacy_floor && !holdFloor;
  let startDeadline = isAide ? request.expires_ms : Infinity;
  if (strictFloor) startDeadline = Math.min(startDeadline, waitingSince + AIDE_FLOOR_WAIT_MS[request.kind]);
  greeting = { ...request, phase: 'waiting', started: false, timer: null, remaining: timeout, waitingSince, holdFloor, strictFloor, startDeadline };
  greeting.expiry = setTimeout(() => finishGreeting('Voice reply expired while waiting for a quiet turn.'), 180000);
  out('greeting-waiting', { id: greeting.id, at_ms: waitingSince });
  settleVoiceTurn();
}

engine.onEvent('audioMixingStateChanged', (state, reason) => {
  // Agora does not identify the mix. No callbacks belong to a waiting job.
  if (!greeting || greeting.phase === 'waiting') return;
  if (state === 710 && !greeting.started) {
    if (engine.adjustAudioMixingPlayoutVolume(0) !== 0) return finishGreeting('Could not silence local greeting playback.');
    greeting.started = true;
    out('greeting-started', { id: greeting.id, at_ms: Date.now() });
  } else if (state === 713 && reason === 723) {
    if (!voiceOnly || greeting.started) finishGreeting('', false);
  } else if (state === 714 || (state === 711 && greeting.phase !== 'paused') || (state === 713 && reason !== 723)) {
    finishGreeting(`Voice greeting stopped (code ${state}/${reason}).`);
  }
});

const kinds = {
  input: {
    event: 'device',
    list: () => engine.getAudioRecordingDevices(),
    current: () => engine.getCurrentAudioRecordingDevice(),
    set: (id) => engine.setAudioRecordingDevice(id),
  },
  output: {
    event: 'output',
    list: () => engine.getAudioPlaybackDevices(),
    current: () => engine.getCurrentAudioPlaybackDevice(),
    set: (id) => engine.setAudioPlaybackDevice(id),
  },
};
for (const k of Object.values(kinds)) Object.assign(k, { want: '', on: '', lost: false, tries: 0, timer: null });

// gate applies what may be sent and heard right now.
function gate() {
  if (muted || kinds.input.lost || !publishing || !connected) finishGreeting();
  engine.muteLocalAudioStream(muted || kinds.input.lost);
  engine.adjustPlaybackSignalVolume(listen && !(publishing && kinds.output.lost) ? 100 : 0);
  syncCapture();
}

// sync makes the SDK use the wanted device of one kind, and reports changes.
function sync(kind) {
  const k = kinds[kind];
  clearTimeout(k.timer);
  if (leaving || !k.want || (kind === 'input' && !publishing)) return;
  let devs;
  try { devs = k.list(); } catch (e) { return; }
  const dev = devs.find((d) => plain(d.devicename) === k.want);
  if (!dev) {
    if (!k.lost) { k.lost = true; k.tries = 0; gate(); out('lost', { kind, name: k.want }); }
    return;
  }
  const current = String(k.current());
  // Only a reading that names a real device counts as proof either way.
  const readable = devs.some((d) => d.deviceid === current);
  const assumed = !readable && (k.tries > 0 || (k.on === k.want && !k.lost));
  if (current === dev.deviceid || assumed) {
    const changed = k.lost || k.on !== k.want;
    k.lost = false; k.on = k.want; k.tries = 0;
    if (changed) { gate(); if (kind === 'input') engine.adjustRecordingSignalVolume(100); out(k.event, { name: k.on }); }
    return;
  }
  k.set(dev.deviceid);
  k.tries++;
  if (k.tries === 6) out('error', { message: `the ${kind} has not switched to "${k.want}" yet; still trying` });
  // Quick retries at first; after that the regular check keeps trying.
  if (k.tries < 6) k.timer = setTimeout(() => sync(kind), 150);
}
const syncAll = () => { sync('input'); sync('output'); };

// choose handles "device <name>" and "output <name>".
function choose(kind, name) {
  const k = kinds[kind];
  if (name !== k.want) {
    let found = false;
    try { found = k.list().some((d) => plain(d.devicename) === name); } catch (e) {}
    if (!found) {
      out('error', { message: `the ${kind} "${name}" is not connected` });
      out(k.event, { name: k.lost ? '' : k.on }); // what is still in use
      return;
    }
    k.want = name; k.tries = 0;
    syncCapture();
  }
  sync(kind);
}


function leave(why) {
  if (leaving) return;
  leaving = why;
  setTranscript('');
  finishGreeting();
  engine.leaveChannel();
  setTimeout(() => { out('left', { why }); process.exit(0); }, 3000); // in case the leave event never comes
}

engine.onEvent('connectionStateChanged', (state) => {
  connected = state === 3;
  lastHumanAt = Date.now();
  if (!connected) finishGreeting();
  syncCapture();
  out('state', { state: STATES[state] || String(state) });
});
engine.onEvent('error', (code, msg) => out('error', { message: `${msg || 'Agora SDK error'} (code ${code})` }));
engine.onEvent('userjoined', (uid) => out('user-joined', { uid }));
engine.onEvent('useroffline', (uid) => out('user-left', { uid }));
engine.onEvent('localAudioStats', (s) => { local = s || {}; });
engine.onEvent('audiovolumeindication', (speakers) => {
  // Fires separately for us (a single entry with uid 0) and for the remote speakers.
  const list = speakers || [];
  const pct = (v) => Math.round((v || 0) / 255 * 100);
  const me = list.find((s) => s.uid === 0);
  // Local volume includes our mixer, so use the SDK's local speech VAD to
  // avoid treating Aide's own voice as an interruption. Remote VAD is absent.
  if (me) {
    const speaking = !voiceOnly && publishing && !muted && !kinds.input.lost && me.vad === 1;
    if (speaking) humanSpeaking(true, cfg.uid);
    out('level', { level: pct(me.volume), speaking });
  } else {
    const others = list.filter(s => s.uid !== cfg.uid && s.volume >= 13);
    if (others.length) {
      const loud = others.filter(s => s.volume >= BARGE_LEVEL);
      const speaker = loud.find(s => s.uid === talkUID) || loud[0];
      humanSpeaking(!!speaker, speaker?.uid);
    }
    out('speakers', { speakers: list.map((s) => ({ uid: s.uid, level: pct(s.volume) })) });
  }
});
engine.onEvent('usermuteaudio', (uid, muted) => out('user-muted', { uid, muted: !!muted }));
engine.onEvent('rtcstats', (s) => {
  if (leaving) return;
  out('stats', {
    bytes: s.txAudioBytes || 0,
    kbps: local.sentBitrate || s.txAudioKBitRate || 0,
    channels: local.numChannels || 0,
    sampleRate: local.sentSampleRate || 0,
    loss: s.txPacketLossRate || 0,
    rtt: s.lastmileDelay || 0,
    rxBytes: s.rxAudioBytes || 0,
    rxKbps: s.rxAudioKBitRate || 0,
  });
});
// For the diagnostic mode: what is really arriving from each remote stream.
if (cfg.diag) {
  const REMOTE = { 0: 'stopped', 1: 'starting', 2: 'decoding', 3: 'frozen', 4: 'failed' };
  engine.onEvent('remoteAudioStats', (s) => out('rx-audio', { uid: s.uid, kbps: s.receivedBitrate || 0, loss: s.audioLossRate || 0, frozen: s.frozenRate || 0 }));
  engine.onEvent('remoteAudioStateChanged', (uid, state, reason) => out('rx-state', { uid, state: REMOTE[state] || String(state), why: String(reason) }));
  engine.onEvent('rejoinchannel', () => out('rejoined'));
  engine.onEvent('connectionlost', () => out('connection-lost'));
}
// A device was plugged in, removed, or the Mac's default changed.
let settle = null;
engine.onEvent('audiodevicestatechanged', () => { clearTimeout(settle); settle = setTimeout(syncAll, 300); });
// Capture itself can fail: no permission, the device is busy, or it stopped delivering.
const CAPTURE = {
  2: 'macOS is not letting this terminal record audio. Allow it in System Settings, Privacy & Security, Microphone, then rejoin',
  3: 'the input is in use by something that will not share it',
  4: 'the input stopped delivering sound',
  5: 'the sound could not be encoded',
};
let captureFails = 0;
engine.onEvent('localAudioStateChanged', (state, err) => {
  if (state === 2) { captureFails = 0; return; } // sending normally
  if (state !== 3 || leaving || !publishing || voiceOnly) return;
  out('error', { message: `${CAPTURE[err] || 'capturing the input failed'} (code ${err})` });
  if (err === 2 || ++captureFails > 3) return;
  setTimeout(() => { // open the device again
    const dev = kinds.input.list().find((d) => plain(d.devicename) === kinds.input.want);
    if (dev && !leaving) kinds.input.set(dev.deviceid);
  }, 1000);
});
engine.onEvent('leavechannel', () => {
  out('left', { why: leaving || 'left' });
  try { engine.release(); } catch (e) {}
  setTimeout(() => process.exit(0), 200);
});
// The stereo music profile sends 128 kbps. This undocumented setting raises it
// (clubhouse-stream.mjs measured 192 kbps taking effect). Set before and after joining.
const setBitrate = () => {
  if (!cfg.bitrate) return;
  try { engine.setParameters(JSON.stringify({ 'che.audio.codec.bitrate': cfg.bitrate * 1000 })); } catch (e) {}
};
engine.onEvent('joinchannel', () => { connected = true; syncCapture(); setBitrate(); out('joined'); });

engine.setChannelProfile(1);        // live broadcast
engine.setClientRole(speaker ? 1 : 2); // broadcaster or audience
engine.setAudioProfile(5, 3); // 48 kHz stereo, high quality; scenario: music streaming
engine.enableAudio();
setBitrate();
// Voice processing off: it ducks, gates and narrows anything that is not speech.
for (const p of ['{"che.audio.enable.aec":false}', '{"che.audio.enable.agc":false}', '{"che.audio.enable.ns":false}']) {
  try { engine.setParameters(p); } catch (e) {}
}

kinds.input.want = speaker && !voiceOnly ? cfg.input : '';
kinds.output.want = cfg.output || '';
if (voiceOnly && engine.adjustRecordingSignalVolume(0) !== 0) {
  out('fatal', { message: 'Could not silence the microphone for generated voice.' });
  process.exit(1);
}
if (speaker && !voiceOnly && !engine.getAudioRecordingDevices().some((d) => plain(d.devicename) === cfg.input)) {
  out('fatal', { message: `the input "${cfg.input}" is no longer connected` });
  process.exit(1);
}
// Nothing is announced for the devices we start on, only for later changes.
kinds.input.on = kinds.input.want;
kinds.output.on = kinds.output.want;
for (const k of Object.values(kinds)) {
  const dev = k.want && k.list().find((d) => plain(d.devicename) === k.want);
  if (dev) k.set(dev.deviceid);
}
gate();
setTimeout(syncAll, 200);
setInterval(syncAll, 2000);
engine.enableAudioVolumeIndication(150, 1, true);

const jr = engine.joinChannel(cfg.token, cfg.channel, '', cfg.uid);
if (jr !== 0) { out('fatal', { message: `could not join the audio channel (code ${jr})` }); process.exit(1); }

let pending = '';
process.stdin.on('data', (chunk) => {
  pending += chunk;
  const lines = pending.split('\n');
  pending = lines.pop();
  for (const line of lines) {
    const cmd = line.replace(/\r$/, '');
    if (cmd === 'mute' || cmd === 'unmute') {
      muted = cmd === 'mute';
      gate();
      out('muted', { muted });
    } else if (!voiceOnly && cmd.startsWith('device ')) {
      choose('input', cmd.slice(7));
    } else if (cmd.startsWith('output ')) {
      choose('output', cmd.slice(7));
    } else if (cmd === 'role audience') {
      publishing = false;
      engine.setClientRole(2);
      gate();
      out('role', { role: 'audience' });
    } else if (cmd === 'listen on' || cmd === 'listen off') {
      listen = cmd === 'listen on';
      gate();
      out('listen', { on: listen });
    } else if (cmd === 'stop') {
      leave('stopped');
    } else if (cmd === 'greeting-stop') {
      finishGreeting('', true, 'stop_command');
    } else if (cmd.startsWith('greeting-stop-waiting ')) {
      if (greeting && greeting.phase === 'waiting' && greeting.id === cmd.slice('greeting-stop-waiting '.length)) {
        finishGreeting('', true, 'waiting_cancelled');
      }
    } else if (cmd.startsWith('greeting ')) {
      playGreeting(cmd.slice(9));
    } else if (cmd.startsWith('transcript ')) {
      const session = cmd.slice(11);
      if (/^[0-9]+$/.test(session) || session === 'off') setTranscript(session === 'off' ? '' : session);
    }
  }
});
process.stdin.on('end', () => leave('stopped')); // parent went away
process.on('SIGTERM', () => leave('stopped'));
process.on('uncaughtException', (e) => out('error', { message: `audio helper: ${e.message}` })); // keep the stream up
process.on('SIGINT', () => {}); // Ctrl-C in the terminal is handled by the parent
