// Native audio sender for clubhouse-stream.mjs. Not run directly.
//
// Runs inside Clubdeck's own Electron binary (as plain Node) so it can load the
// Agora native SDK that ships with Clubdeck. This is the same SDK and audio
// path the real apps use: 48 kHz stereo music profile, voice processing off.

const cfg = JSON.parse(process.env.CLUBHOUSE_STREAM_CFG);
const agora = require(cfg.addon);

const out = (type, data = {}) => process.stdout.write('@@' + JSON.stringify({ type, ...data }) + '\n');
const STATES = { 1: 'DISCONNECTED', 2: 'CONNECTING', 3: 'CONNECTED', 4: 'RECONNECTING', 5: 'FAILED' };

const engine = new agora.NodeRtcEngine();
const rc = engine.initialize(cfg.appId, 0xffffffff, { filePath: cfg.logFile, fileSize: 2048, level: 1 });
if (rc !== 0) { out('fatal', { message: `Agora native SDK failed to start (code ${rc})` }); process.exit(1); }

let prevState = 'DISCONNECTED';
let local = {};
let level = 0;
let leaving = null;

function leave(why) {
  if (leaving) return;
  leaving = why;
  try { engine.stopAudioMixing(); } catch (e) {}
  engine.leaveChannel();
  setTimeout(() => { out('left', { why }); process.exit(0); }, 3000); // in case the leave event never comes
}

engine.onEvent('connectionStateChanged', (state) => {
  const cur = STATES[state] || String(state);
  out('state', { cur, prev: prevState });
  prevState = cur;
});
engine.onEvent('error', (code, msg) => out('exception', { code, msg: msg || 'native SDK error' }));
engine.onEvent('userjoined', (uid) => out('user-joined', { uid }));
engine.onEvent('useroffline', (uid) => out('user-left', { uid }));
engine.onEvent('localAudioStats', (s) => { local = s || {}; });
engine.onEvent('audiovolumeindication', (speakers, n, total) => {
  // Fires separately for remote speakers (often an empty list) and for us (uid 0); only ours is the input level.
  const me = (speakers || []).find((s) => s.uid === 0);
  if (me) level = Math.round((me.volume || 0) / 255 * 100);
});
engine.onEvent('rtcstats', (s) => {
  if (leaving) return;
  out('stats', {
    bytes: s.txAudioBytes, bitrate: (local.sentBitrate || s.txAudioKBitRate || 0) * 1000,
    codec: local.numChannels ? `${local.numChannels === 2 ? 'stereo' : 'MONO'} ${local.sentSampleRate} Hz` : '',
    level, loss: (s.txPacketLossRate || 0) / 100, rtt: (s.lastmileDelay || 0) / 1000,
  });
});
engine.onEvent('audioMixingStateChanged', (state, reason) => {
  if (state === 714) { out('fatal', { message: `could not play the audio file (reason ${reason})` }); leave('failed'); }
  if (state === 713 && !cfg.loop) leave('finished');
});
engine.onEvent('leavechannel', () => {
  out('left', { why: leaving || 'left' });
  try { engine.release(); } catch (e) {}
  setTimeout(() => process.exit(0), 200);
});
// The stereo music profile sends 128 kbps. This undocumented setting raises it (measured: 192 kbps takes effect).
const setBitrate = () => { try { engine.setParameters(JSON.stringify({ 'che.audio.codec.bitrate': cfg.bitrate * 1000 })); } catch (e) {} };

engine.onEvent('joinchannel', () => {
  out('joined', { others: [] });
  setBitrate();
  if (cfg.file) {
    const r = engine.startAudioMixing(cfg.file, false, true, cfg.loop ? -1 : 1, 0);
    if (r !== 0) { out('fatal', { message: `could not start the audio file (code ${r})` }); return leave('failed'); }
  }
  out('published', { seconds: 0 });
});

engine.setChannelProfile(1);  // live broadcast
engine.setClientRole(1);      // broadcaster
engine.setAudioProfile(5, 3); // 48 kHz stereo, high-quality music; scenario: music streaming
engine.enableAudio();
setBitrate();
// Voice processing off: it ducks, gates and narrows music.
for (const p of ['{"che.audio.enable.aec":false}', '{"che.audio.enable.agc":false}', '{"che.audio.enable.ns":false}']) {
  try { engine.setParameters(p); } catch (e) {}
}

if (cfg.device) {
  const inputs = engine.getAudioRecordingDevices();
  const want = cfg.device.toLowerCase();
  const dev = inputs.find((d) => d.devicename.toLowerCase() === want) || inputs.find((d) => d.devicename.toLowerCase().includes(want));
  if (!dev) {
    out('fatal', { message: `no audio input named "${cfg.device}". Found: ${inputs.map((d) => d.devicename).join(', ')}` });
    process.exit(1);
  }
  engine.setAudioRecordingDevice(dev.deviceid);
  engine.adjustRecordingSignalVolume(100);
  out('device', { label: dev.devicename, native: true });
}
engine.enableAudioVolumeIndication(1000, 3, false);

const jr = engine.joinChannel(cfg.token, cfg.channel, '', cfg.uid);
if (jr !== 0) { out('fatal', { message: `could not join the audio channel (code ${jr})` }); process.exit(1); }

process.on('SIGTERM', () => leave('stopped'));
process.on('SIGINT', () => leave('stopped'));
