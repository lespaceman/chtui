#!/usr/bin/env node
// Creates a Clubhouse room (friends only by default), joins its Agora audio
// channel as a speaker, and streams an audio file into it.
//
// Credentials come from Clubdeck's saved login
// (~/Library/Application Support/Clubdeck/profile.json), so Clubdeck must have
// been logged in on this Mac. Audio is published by a headless Chrome running
// Agora's web SDK; nothing is installed besides a cached copy of that SDK.
//
//   node clubhouse-stream.mjs                          friends-only room, spoken test phrase on loop
//   node clubhouse-stream.mjs --audio song.mp3         stream your own file (wav, mp3, m4a, ogg)
//   node clubhouse-stream.mjs --device "BlackHole 2ch" stream live from an input device (Spotify via BlackHole)
//   node clubhouse-stream.mjs --duration 60            stop and end the room after 60 seconds
//   node clubhouse-stream.mjs --once                   play the file once, then end the room
//   node clubhouse-stream.mjs --topic "listening party" --privacy friend_of_friend
//   node clubhouse-stream.mjs --device "BlackHole 2ch" --topic "listening party" --public
//   node clubhouse-stream.mjs --mod "Jane Doe"         make Jane a moderator once she joins (or type: mod Jane Doe)
//   node clubhouse-stream.mjs --channel mWJKJy7n       join an existing room instead of creating one
//
// Ctrl-C stops the stream. A room this script created is ended; a room it
// joined with --channel is only left.

import { spawn, spawnSync } from 'node:child_process';
import { createServer } from 'node:http';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { homedir, tmpdir } from 'node:os';
import { dirname, extname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseArgs } from 'node:util';
import { createInterface } from 'node:readline';

const { values: opt } = parseArgs({
  options: {
    audio: { type: 'string' },
    device: { type: 'string' },
    bitrate: { type: 'string', default: '192' },
    engine: { type: 'string' },
    clubdeck: { type: 'string', default: '/Applications/Clubdeck.app' },
    say: { type: 'string', default: 'This is a test audio stream, sent from a script.' },
    topic: { type: 'string', default: 'audio test' },
    privacy: { type: 'string', default: 'friend' },
    public: { type: 'boolean', default: false },
    channel: { type: 'string' },
    'channel-id': { type: 'string' },
    mod: { type: 'string', multiple: true, default: [] },
    duration: { type: 'string' },
    once: { type: 'boolean', default: false },
    keep: { type: 'boolean', default: false },
    profile: { type: 'string', default: join(homedir(), 'Library/Application Support/Clubdeck/profile.json') },
    chrome: { type: 'string', default: '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' },
    verbose: { type: 'boolean', short: 'v', default: false },
    help: { type: 'boolean', short: 'h', default: false },
  },
});

if (opt.help) {
  console.log(`Usage: node clubhouse-stream.mjs [options]

  --audio <file>     audio file to stream (wav, mp3, m4a, ogg). Default: a spoken test phrase
  --device <name>    stream live from an audio input instead, e.g. "BlackHole 2ch"
                     (whatever the Mac plays into that device goes to the room)
  --engine <name>    native (default when Clubdeck is installed) or web.
                     native uses the Agora SDK inside Clubdeck with its 48 kHz stereo music
                     profile, the same sender the real apps use. web uses headless Chrome.
  --bitrate <kbps>   stereo bitrate at 48 kHz (default: 192; the native profile alone gives 128)
  --say <text>       text for the spoken test phrase when --audio is not given
  --topic <text>     room title (default: "audio test")
  --privacy <level>  friend (default), friend_of_friend, social or public
  --public           open the room to everyone; same as --privacy public
  --channel <id>     join this existing room instead of creating one (also --channel-id)
  --mod <user>       make this person a moderator as soon as they are in the room.
                     Takes a name, @username or numeric user id; repeat for several people.
                     Default: nobody. --mod none also turns it off
  --duration <sec>   stop after this many seconds (default: until Ctrl-C)
  --once             play the file once instead of looping, then stop
  --keep             leave the room open on exit instead of ending it
  --profile <file>   Clubdeck profile.json holding the login
  --chrome <path>    Chrome binary to run headless
  -v, --verbose      print every event from the audio page

While streaming, type a command and press Enter:
  mod <user>         make someone a moderator (waits for them if they have not joined yet)
  who                list the people in the room
`);
  process.exit(0);
}

if (opt.public) opt.privacy = 'public';
if (opt['channel-id']) opt.channel = opt['channel-id'];

const HERE = dirname(fileURLToPath(import.meta.url));
const SDK_VERSION = '4.23.4';
const SDK_URL = `https://cdn.jsdelivr.net/npm/agora-rtc-sdk-ng@${SDK_VERSION}/AgoraRTC_N-production.js`;
const SDK_FILE = join(HERE, '.cache', `AgoraRTC_N-${SDK_VERSION}.js`);

const stamp = () => new Date().toTimeString().slice(0, 8);
const say = (msg) => console.log(`[${stamp()}] ${msg}`);
const die = (msg) => { console.error(`[${stamp()}] error: ${msg}`); process.exit(1); };
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// ---------- Clubhouse API ----------

if (!existsSync(opt.profile)) die(`no Clubdeck login found at ${opt.profile}. Log in to Clubdeck first.`);
const profile = JSON.parse(readFileSync(opt.profile, 'utf8'));
const authToken = profile.token || profile.tokens?.auth;
if (!authToken || !profile.userId) die('the Clubdeck profile has no login token. Log in to Clubdeck first.');

const API = profile.apiRoot || 'https://www.clubhouseapi.com/api';
const HEADERS = {
  'User-Agent': profile.userAgentStatic || profile.userAgent,
  'CH-Languages': profile.languages || 'en-US',
  'CH-Locale': profile.locale || 'en_US',
  'CH-AppVersion': profile.appVersion,
  'CH-AppBuild': profile.appBuild,
  'CH-DeviceId': profile.deviceId,
  'CH-UserId': String(profile.userId),
  Authorization: `Token ${authToken}`,
  Accept: 'application/json',
  'Accept-Language': profile.acceptLanguages || 'en-US;q=1',
  'Content-Type': 'application/json; charset=utf-8',
};

async function api(path, body = {}) {
  const res = await fetch(`${API}/${path}`, { method: 'POST', headers: HEADERS, body: JSON.stringify(body), signal: AbortSignal.timeout(20000) });
  const text = await res.text();
  let json;
  try { json = JSON.parse(text); } catch { json = null; }
  if (!res.ok || !json || json.success === false) {
    throw new Error(`${path} failed (HTTP ${res.status}): ${json?.error_message || json?.detail || text.slice(0, 200)}`);
  }
  return json;
}

// ---------- audio file ----------

function toneWav(seconds = 3, hz = 440, rate = 48000) {
  const n = seconds * rate;
  const buf = Buffer.alloc(44 + n * 2);
  buf.write('RIFF', 0); buf.writeUInt32LE(36 + n * 2, 4); buf.write('WAVEfmt ', 8);
  buf.writeUInt32LE(16, 16); buf.writeUInt16LE(1, 20); buf.writeUInt16LE(1, 22);
  buf.writeUInt32LE(rate, 24); buf.writeUInt32LE(rate * 2, 28); buf.writeUInt16LE(2, 32); buf.writeUInt16LE(16, 34);
  buf.write('data', 36); buf.writeUInt32LE(n * 2, 40);
  for (let i = 0; i < n; i++) {
    const fade = Math.min(1, i / 2400, (n - i) / 2400);
    buf.writeInt16LE(Math.round(Math.sin((2 * Math.PI * hz * i) / rate) * 0.3 * fade * 32767), 44 + i * 2);
  }
  return buf;
}

const MIME = { '.wav': 'audio/wav', '.mp3': 'audio/mpeg', '.m4a': 'audio/mp4', '.aac': 'audio/aac', '.ogg': 'audio/ogg', '.opus': 'audio/ogg', '.flac': 'audio/flac' };
const workDir = mkdtempSync(join(tmpdir(), 'clubhouse-stream-'));

function loadAudio() {
  if (opt.device) return { data: Buffer.alloc(0), mime: 'audio/wav', label: `live input "${opt.device}"`, file: null };
  if (opt.audio) {
    const file = resolve(opt.audio);
    if (!existsSync(file)) die(`audio file not found: ${file}`);
    return { data: readFileSync(file), mime: MIME[extname(file).toLowerCase()] || 'application/octet-stream', label: file, file };
  }
  const file = join(workDir, 'sample.wav');
  const r = spawnSync('say', ['-o', file, '--data-format=LEI16@48000', opt.say]);
  if (r.status === 0 && existsSync(file)) return { data: readFileSync(file), mime: 'audio/wav', label: `spoken phrase "${opt.say}"`, file };
  writeFileSync(file, toneWav());
  return { data: readFileSync(file), mime: 'audio/wav', label: 'a 440 Hz test tone', file };
}

// ---------- the page that publishes audio (runs in headless Chrome) ----------

const PAGE = `<!doctype html><meta charset="utf-8"><title>clubhouse-stream</title>
<script>
// Remember every peer connection the SDK opens, to read codec settings and network stats.
const peerConnections = [];
const NativePC = window.RTCPeerConnection;
window.RTCPeerConnection = function (...args) { const pc = new NativePC(...args); peerConnections.push(pc); return pc; };
window.RTCPeerConnection.prototype = NativePC.prototype;
Object.setPrototypeOf(window.RTCPeerConnection, NativePC);
function opusParams(sdp) {
  const lines = (sdp || '').split(String.fromCharCode(10)).map((l) => l.trim());
  const map = lines.find((l) => l.toLowerCase().startsWith('a=rtpmap:') && l.toLowerCase().includes(' opus/48000'));
  if (!map) return null;
  const pt = map.slice(9).split(' ')[0];
  const fmtp = lines.find((l) => l.startsWith('a=fmtp:' + pt + ' ')) || '';
  if (!fmtp) return {};
  return Object.fromEntries(fmtp.slice(fmtp.indexOf(' ') + 1).split(';').map((kv) => kv.trim().split('=')).filter((kv) => kv[0]));
}
async function networkStats() {
  const out = {};
  for (const pc of peerConnections) {
    if (pc.connectionState === 'closed') continue;
    const stats = await pc.getStats().catch(() => null);
    if (!stats) continue;
    stats.forEach((r) => {
      if (r.type === 'outbound-rtp' && r.kind === 'audio' && r.targetBitrate) out.target = r.targetBitrate;
      if (r.type === 'remote-inbound-rtp' && r.kind === 'audio') {
        if (r.fractionLost != null) out.loss = r.fractionLost;
        if (r.roundTripTime != null) out.rtt = r.roundTripTime;
        if (r.jitter != null) out.jitter = r.jitter;
      }
    });
  }
  return out;
}
</script>
<script src="/sdk.js"></script>
<script>
const report = (type, data) => fetch('/event', { method: 'POST', body: JSON.stringify({ type, ...data }) }).catch(() => {});
window.onerror = (m) => report('error', { message: String(m) });
window.onunhandledrejection = (e) => report('error', { message: String(e.reason && e.reason.message || e.reason) });
(async () => {
  const cfg = await (await fetch('/config')).json();
  AgoraRTC.setLogLevel(cfg.verbose ? 1 : 3);
  AgoraRTC.disableLogUpload && AgoraRTC.disableLogUpload();
  const client = AgoraRTC.createClient({ mode: 'live', codec: 'vp8' });
  client.on('connection-state-change', (cur, prev, reason) => report('state', { cur, prev, reason }));
  client.on('user-joined', (u) => report('user-joined', { uid: u.uid }));
  client.on('user-left', (u, reason) => report('user-left', { uid: u.uid, reason }));
  client.on('token-privilege-will-expire', () => report('token-expiring', {}));
  client.on('exception', (e) => report('exception', { code: e.code, msg: e.msg }));
  await client.setClientRole('host');
  await client.join(cfg.appId, cfg.channel, cfg.token, cfg.uid);
  report('joined', { others: client.remoteUsers.map((u) => u.uid) });
  const encoderConfig = { sampleRate: 48000, stereo: true, bitrate: cfg.bitrate };
  let track;
  let finished = false;
  if (cfg.device) {
    // Ask once so Chrome reveals device names, then pick the input by name.
    (await navigator.mediaDevices.getUserMedia({ audio: true })).getTracks().forEach((t) => t.stop());
    const inputs = (await navigator.mediaDevices.enumerateDevices())
      .filter((d) => d.kind === 'audioinput' && d.deviceId !== 'default' && d.deviceId !== 'communications');
    const want = cfg.device.toLowerCase();
    const dev = inputs.find((d) => d.label.toLowerCase() === want) || inputs.find((d) => d.label.toLowerCase().includes(want));
    if (!dev) throw new Error('no audio input named "' + cfg.device + '". Found: ' + inputs.map((d) => d.label).join(', '));
    // Voice processing off: it would duck, gate and band-limit music.
    track = await AgoraRTC.createMicrophoneAudioTrack({ microphoneId: dev.deviceId, AEC: false, ANS: false, AGC: false, encoderConfig });
    const st = track.getMediaStreamTrack().getSettings();
    report('device', { label: dev.label, sampleRate: st.sampleRate, channels: st.channelCount, aec: st.echoCancellation, ns: st.noiseSuppression, agc: st.autoGainControl });
  } else {
    track = await AgoraRTC.createBufferSourceAudioTrack({ source: location.origin + '/audio', encoderConfig });
    track.on('source-state-change', (state) => { if (state === 'stopped') finished = true; report('source', { state }); });
    track.startProcessAudioBuffer({ loop: cfg.loop });
  }
  await client.publish([track]);
  report('published', { seconds: track.duration || 0 });
  setTimeout(() => {
    for (const pc of peerConnections) {
      const sending = pc.getSenders().some((s) => s.track && s.track.kind === 'audio');
      if (!sending) continue;
      report('codec', { offered: opusParams(pc.localDescription && pc.localDescription.sdp), accepted: opusParams(pc.remoteDescription && pc.remoteDescription.sdp) });
    }
  }, 1500);
  let leaving = false;
  async function leave(why) {
    if (leaving) return; leaving = true;
    try { track.stopProcessAudioBuffer && track.stopProcessAudioBuffer(); } catch (e) {}
    try { track.close(); await client.leave(); } catch (e) {}
    await report('left', { why });
  }
  setInterval(async () => {
    if (leaving) return;
    const s = client.getLocalAudioStats();
    const net = await networkStats();
    report('stats', { loss: net.loss, rtt: net.rtt, jitter: net.jitter, target: net.target, bytes: s.sendBytes, packets: s.sendPackets, bitrate: s.sendBitrate, level: Math.round(track.getVolumeLevel() * 100), codec: s.codecType, state: client.connectionState });
    if (finished && !cfg.loop) return leave('finished');
    const cmd = await (await fetch('/cmd')).text().catch(() => '');
    if (cmd === 'stop') leave('stopped');
  }, 1000);
})().catch((e) => report('fatal', { message: String(e && e.message || e), code: e && e.code }));
</script>`;

// ---------- run ----------

async function fetchSdk() {
  if (existsSync(SDK_FILE)) return readFileSync(SDK_FILE);
  say(`Downloading Agora web SDK ${SDK_VERSION} (one time)…`);
  const res = await fetch(SDK_URL, { signal: AbortSignal.timeout(60000) });
  if (!res.ok) throw new Error(`could not download the Agora SDK: HTTP ${res.status}`);
  const data = Buffer.from(await res.arrayBuffer());
  mkdirSync(dirname(SDK_FILE), { recursive: true });
  writeFileSync(SDK_FILE, data);
  return data;
}

// Pick the audio engine. Native = the Agora SDK bundled with Clubdeck, run in Clubdeck's own binary.
const NATIVE_BIN = join(opt.clubdeck, 'Contents/MacOS/Clubdeck');
const NATIVE_ADDON = join(opt.clubdeck, 'Contents/Resources/app.asar.unpacked/node_modules/agora-electron-sdk/build/Release/agora_node_ext.node');
const NATIVE_WORKER = join(HERE, 'clubhouse-native-worker.cjs');
const nativeAvailable = existsSync(NATIVE_BIN) && existsSync(NATIVE_ADDON) && existsSync(NATIVE_WORKER);
const ENGINE = opt.engine || (nativeAvailable ? 'native' : 'web');
if (!['native', 'web'].includes(ENGINE)) die('--engine must be native or web');
if (ENGINE === 'native' && !nativeAvailable) die(`the native engine needs Clubdeck at ${opt.clubdeck} and ${NATIVE_WORKER}. Use --engine web.`);
if (ENGINE === 'web' && !existsSync(opt.chrome)) die(`Chrome not found at ${opt.chrome}. Pass --chrome <path>.`);
const sdk = ENGINE === 'web' ? await fetchSdk().catch((e) => die(e.message)) : null;
const audio = loadAudio();

// 1. Create (or join) the room and get an Agora token that may publish.
let room;
let created = false;
try {
  if (opt.channel) {
    room = await api('join_channel', { channel: opt.channel, logging_context: null });
    const me = (room.users || []).find((u) => u.user_id === profile.userId);
    if (!me?.is_speaker) {
      const speaker = await api('become_speaker', { channel_id: null, client_leave_reason: null, channel: opt.channel, source: null, logging_context: null });
      room.token = speaker.token;
    }
    say(`Joined room ${room.channel} "${room.topic ?? ''}" (${room.privacy_settings?.display_text ?? 'unknown audience'}).`);
  } else {
    room = await api('create_channel', { topic: opt.topic, privacy_level: opt.privacy, is_replay_enabled: false, is_chat_enabled: true, source: 14 });
    created = true;
    say(`Created room ${room.channel} "${room.topic}", open to ${room.privacy_settings?.display_text ?? opt.privacy}.`);
    if (room.url) say(`Room link: ${room.url.split('?')[0]}`);
  }
} catch (e) {
  rmSync(workDir, { recursive: true, force: true });
  die(e.message);
}
if (!room.token) die('the API did not return an audio token for this room.');

// 2. Local server: hands the page its config and audio, and receives its events.
let command = '';
let published = false;
let lastStats = null;
let lastPrinted = 0;
let gone = null;
const pageGone = new Promise((r) => (gone = r));
const config = {
  appId: profile.agoraKey, channel: room.channel, token: room.token, uid: profile.userId,
  loop: !opt.once, verbose: opt.verbose, device: opt.device || null, bitrate: Number(opt.bitrate),
};

function onEvent(e) {
  if (opt.verbose) say(`page: ${JSON.stringify(e)}`);
  switch (e.type) {
    case 'state':
      if (!opt.verbose) say(`Agora connection: ${e.prev} → ${e.cur}${e.reason ? ` (${e.reason})` : ''}`);
      break;
    case 'joined':
      say(`Joined the Agora channel as user ${config.uid} (${ENGINE} engine).`);
      break;
    case 'published':
      published = true;
      say(`Streaming ${audio.label}${opt.device || opt.once ? '' : ', looping'}. Ctrl-C to stop.`);
      break;
    case 'device':
      if (e.native) { say(`Capturing "${e.label}" with the 48 kHz stereo music profile, voice processing off.`); break; }
      say(`Capturing "${e.label}": ${e.sampleRate} Hz, ${e.channels} channel(s), echo cancel ${e.aec ? 'on' : 'off'}, noise suppression ${e.ns ? 'on' : 'off'}, auto gain ${e.agc ? 'on' : 'off'}.`);
      break;
    case 'codec': {
      const a = e.accepted || {};
      const o = e.offered || {};
      const kbps = (v) => (v ? `${Math.round(v / 1000)} kbps` : 'not set');
      say(`Opus as negotiated with Agora: ${a.stereo === '1' ? 'stereo' : 'MONO'}, max ${kbps(a.maxaveragebitrate)} (we asked for ${o.stereo === '1' ? 'stereo' : 'mono'}, ${kbps(o.maxaveragebitrate)}), ` +
        `loss protection ${a.useinbandfec === '1' ? 'on' : 'off'}, silence suppression ${a.usedtx === '1' ? 'ON' : 'off'}.`);
      break;
    }
    case 'stats':
      lastStats = e;
      if (!opt.verbose && e.bytes && Date.now() - lastPrinted >= 5000) {
        lastPrinted = Date.now();
        say(`  sent ${(e.bytes / 1024).toFixed(0)} KB, ${(e.bitrate / 1000).toFixed(0)} kbps ${e.codec ?? ''}, input level ${e.level}%${e.level === 0 ? ' (silence)' : ''}` +
          (e.loss != null ? `, loss ${(e.loss * 100).toFixed(1)}%` : '') + (e.rtt != null ? `, round trip ${Math.round(e.rtt * 1000)} ms` : ''));
      }
      break;
    case 'user-joined':
      say(`Listener joined: user ${e.uid}`);
      break;
    case 'user-left':
      say(`Listener left: user ${e.uid}`);
      break;
    case 'left':
      gone(e.why);
      break;
    case 'fatal':
    case 'error':
    case 'exception':
      say(`Sender ${e.type}: ${e.message ?? e.msg} ${e.code ?? ''}`);
      if (e.type === 'fatal') gone('failed');
      break;
  }
}

const server = createServer((req, res) => {
  const send = (type, body) => { res.writeHead(200, { 'Content-Type': type, 'Cache-Control': 'no-store' }); res.end(body); };
  if (req.url === '/') return send('text/html', PAGE);
  if (req.url === '/sdk.js') return send('application/javascript', sdk);
  if (req.url === '/config') return send('application/json', JSON.stringify(config));
  if (req.url === '/audio') return send(audio.mime, audio.data);
  if (req.url === '/cmd') return send('text/plain', command);
  if (req.url === '/event' && req.method === 'POST') {
    let body = '';
    req.on('data', (c) => (body += c));
    req.on('end', () => { try { onEvent(JSON.parse(body)); } catch {} send('text/plain', 'ok'); });
    return;
  }
  res.writeHead(404); res.end();
});
// 3. Start the sender: the native worker, or headless Chrome with its own throwaway profile.
let sender;
if (ENGINE === 'native') {
  const workerCfg = { ...config, addon: NATIVE_ADDON, file: audio.file, logFile: join(workDir, 'agora.log') };
  sender = spawn(NATIVE_BIN, [NATIVE_WORKER], {
    env: { ...process.env, ELECTRON_RUN_AS_NODE: '1', CLUBHOUSE_STREAM_CFG: JSON.stringify(workerCfg) },
    stdio: ['ignore', 'pipe', opt.verbose ? 'inherit' : 'ignore'],
  });
  let pendingOut = '';
  sender.stdout.on('data', (chunk) => {
    pendingOut += chunk;
    const lines = pendingOut.split('\n');
    pendingOut = lines.pop();
    for (const line of lines) {
      if (!line.startsWith('@@')) continue;
      try { onEvent(JSON.parse(line.slice(2))); } catch {}
    }
  });
  sender.on('exit', () => gone('sender exited'));
} else {
  await new Promise((r) => server.listen(0, '127.0.0.1', r));
  const pageUrl = `http://127.0.0.1:${server.address().port}/`;
  sender = spawn(opt.chrome, [
    '--headless=new', `--user-data-dir=${join(workDir, 'chrome')}`, '--no-first-run', '--no-default-browser-check',
    '--autoplay-policy=no-user-gesture-required', '--disable-background-timer-throttling', '--disable-renderer-backgrounding',
    '--use-fake-ui-for-media-stream', '--mute-audio', pageUrl,
  ], { stdio: 'ignore' });
  sender.on('exit', () => gone('chrome exited'));
}

// 4. Moderators: --mod names and "mod <user>" typed while streaming.
const describe = (u) => `${u.name ?? 'user'}${u.username ? ` (@${u.username})` : ''} [${u.user_id}]`;
const roomUsers = async () => (await api('get_channel', { channel: room.channel, channel_id: null })).users || [];

function findUser(users, query) {
  const q = query.trim().replace(/^@/, '').toLowerCase();
  if (/^\d+$/.test(q)) return users.filter((u) => String(u.user_id) === q);
  const exact = users.filter((u) => u.username?.toLowerCase() === q || u.name?.toLowerCase() === q);
  if (exact.length) return exact;
  return users.filter((u) => u.name?.toLowerCase().includes(q) || u.username?.toLowerCase().includes(q));
}

let stopping = false;
const wantMods = new Map(); // query -> { invited, waiting } for people still to be promoted
let modBusy = false;
async function promoteMods() {
  if (modBusy || stopping || !wantMods.size) return;
  modBusy = true;
  try {
    const users = await roomUsers();
    for (const [query, state] of wantMods) {
      const hits = findUser(users, query).filter((u) => u.user_id !== profile.userId);
      if (!hits.length) {
        if (!state.waiting) say(`"${query}" is not in the room yet; will make them a moderator when they join.`);
        state.waiting = true;
        continue;
      }
      if (hits.length > 1) {
        say(`"${query}" matches ${hits.length} people: ${hits.map(describe).join(', ')}. Use the numeric id.`);
        wantMods.delete(query);
        continue;
      }
      const u = hits[0];
      if (u.is_moderator) { say(`${describe(u)} is already a moderator.`); wantMods.delete(query); continue; }
      try {
        await api('make_moderator', { user_id: u.user_id, channel: room.channel });
        u.is_moderator = true;
        say(`Made ${describe(u)} a moderator.`);
        wantMods.delete(query);
      } catch (e) {
        if (u.is_speaker) { say(`Could not make ${describe(u)} a moderator: ${e.message}`); wantMods.delete(query); continue; }
        if (state.invited) continue;
        // Only people on stage can moderate: invite them up and promote once they accept.
        try {
          await api('invite_speaker', { user_id: u.user_id, channel: room.channel });
          state.invited = true;
          say(`${describe(u)} is in the audience; invited them to speak and will make them a moderator once they accept.`);
        } catch (e2) {
          say(`Could not make ${describe(u)} a moderator (${e.message}) or invite them to speak (${e2.message}).`);
          wantMods.delete(query);
        }
      }
    }
  } catch (e) {
    say(`Could not read the room: ${e.message}`);
  } finally {
    modBusy = false;
  }
}
const wantMod = (query) => { wantMods.set(query, { invited: false, waiting: false }); promoteMods(); };
const modTimer = setInterval(promoteMods, 5000);

const input = createInterface({ input: process.stdin, terminal: false });
input.on('line', async (line) => {
  const [cmd, ...rest] = line.trim().split(/\s+/);
  const arg = rest.join(' ');
  if (!cmd) return;
  if (cmd === 'mod' && arg) return wantMod(arg);
  if (cmd === 'who') {
    try {
      const users = await roomUsers();
      say(`${users.length} in the room:`);
      for (const u of users) say(`  ${describe(u)}${u.is_moderator ? ' moderator' : u.is_speaker ? ' speaker' : ''}`);
    } catch (e) { say(`Could not read the room: ${e.message}`); }
    return;
  }
  say('Commands: mod <name, @username or user id>, who');
});
for (const query of opt.mod) if (query !== 'none') wantMod(query);

// 5. Keep the room alive, and clean up on exit.
const ping = setInterval(() => api('active_ping', { channel: room.channel, channel_id: null }).catch((e) => say(`ping failed: ${e.message}`)), 30000);

async function stop(why) {
  if (stopping) return;
  stopping = true;
  clearInterval(ping);
  clearInterval(modTimer);
  input.close();
  say(`Stopping (${why})…`);
  command = 'stop';
  if (ENGINE === 'native') sender.kill('SIGTERM');
  await Promise.race([pageGone, sleep(5000)]);
  sender.kill(ENGINE === 'native' ? 'SIGKILL' : 'SIGTERM');
  try {
    if (created && !opt.keep) {
      try {
        await api('end_channel', { channel: room.channel, channel_id: null });
        say(`Ended room ${room.channel}.`);
      } catch (e) {
        await api('leave_channel', { channel: room.channel, channel_id: null });
        say(`Could not end room ${room.channel} (${e.message}); left it instead.`);
      }
    } else if (!opt.keep) {
      await api('leave_channel', { channel: room.channel, channel_id: null });
      say(`Left room ${room.channel}.`);
    } else {
      say(`Room ${room.channel} left open (--keep).`);
    }
  } catch (e) {
    say(`Could not close the room: ${e.message}`);
  }
  if (server.listening) server.close();
  await sleep(300);
  rmSync(workDir, { recursive: true, force: true });
  if (lastStats) say(`Total sent: ${(lastStats.bytes / 1024).toFixed(0)} KB.`);
  process.exit(published && lastStats?.bytes > 0 ? 0 : 1);
}

process.on('SIGINT', () => stop('Ctrl-C'));
process.on('SIGTERM', () => stop('terminated'));
if (opt.duration) setTimeout(() => stop(`${opt.duration}s elapsed`), Number(opt.duration) * 1000);
setTimeout(() => { if (!published) stop('audio never started within 30s'); }, 30000);
pageGone.then((why) => stop(why === 'finished' ? 'file finished' : `sender ${why}`));
