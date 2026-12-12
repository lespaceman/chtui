// Test-only worker: joins only the newly created room passed by boundary_probe.py.
// Host publishes generated WAV files, replacing microphone input. Listener logs
// decoded volume indications and receive counters only; no audio is recorded.
const readline = require('readline');
const cfg = JSON.parse(process.env.CHTUI_BOUNDARY_CFG);
delete process.env.CHTUI_BOUNDARY_CFG;
const { NodeRtcEngine } = require(cfg.addon);
const engine = new NodeRtcEngine();
const out = (event, fields = {}) => process.stdout.write('@@' + JSON.stringify({ event, ...fields }) + '\n');
let stopping = false, joined = false, playing = '', started = false, timer;
const states = { 1: 'disconnected', 2: 'connecting', 3: 'connected', 4: 'reconnecting', 5: 'failed' };
function stop(reason = 'requested') {
  if (stopping) return;
  stopping = true; clearTimeout(timer);
  try { engine.muteLocalAudioStream(true); } catch {}
  if (cfg.role === 'host') { try { engine.stopAudioMixing(); } catch {} }
  try { engine.leaveChannel(); } catch {}
  setTimeout(() => process.exit(0), 2500);
}
function fatal(message) { out('fatal', { message }); stop('error'); }
function must(label, fn) {
  let rc; try { rc = fn(); } catch { rc = 'exception'; }
  if (rc !== 0) { fatal(label + ' failed: ' + rc); return false; }
  return true;
}
if (!must('initialize', () => engine.initialize(cfg.appId, 0xffffffff, { filePath: cfg.logFile, fileSize: 2048, level: 1 }))) return;
engine.onEvent('connectionStateChanged', state => out('state', { state: states[state] || String(state) }));
engine.onEvent('joinchannel', () => { joined = true; out('joined'); });
engine.onEvent('rejoinchannel', () => out('rejoined'));
engine.onEvent('connectionlost', () => out('connection_lost'));
engine.onEvent('error', code => out('error', { code }));
engine.onEvent('leavechannel', () => {
  out('left'); try { engine.release(); } catch {}
  setTimeout(() => process.exit(0), 100);
});
engine.onEvent('userjoined', uid => {
  if (uid !== cfg.peerUID) out('unexpected_peer');
});
engine.onEvent('rtcstats', s => out('stats', { rx: s.rxAudioBytes || 0, tx: s.txAudioBytes || 0, rxKbps: s.rxAudioKBitRate || 0 }));
engine.onEvent('remoteAudioStateChanged', (uid, state, reason) => {
  if (uid === cfg.peerUID) out('remote_state', { state, reason });
});
engine.onEvent('audiovolumeindication', speakers => {
  if (cfg.role !== 'listener' || stopping) return;
  const list = speakers || [];
  if (list.length === 1 && list[0].uid === 0) return; // local capture callback
  if (list.some(s => s.uid !== 0 && s.uid !== cfg.peerUID)) return out('unexpected_peer');
  const peer = list.find(s => s.uid === cfg.peerUID);
  out('level', { level: peer ? peer.volume : 0 }); // raw decoded SDK level, 0..255
});
engine.onEvent('audioMixingStateChanged', (state, reason) => {
  if (stopping || cfg.role !== 'host') return;
  if (state === 714 || state === 711) return fatal('mixing failed or paused: ' + state + '/' + reason);
  if (state === 710 && !started && playing) {
    clearTimeout(timer);
    if (!must('mixing playback mute', () => engine.adjustAudioMixingPlayoutVolume(0))) return;
    if (!must('microphone zero', () => engine.adjustRecordingSignalVolume(0))) return;
    if (!must('publish file', () => engine.muteLocalAudioStream(false))) return;
    started = true; out('challenge_started', { id: playing });
  } else if (state === 713 && started) {
    engine.muteLocalAudioStream(true);
    out('challenge_ended', { id: playing }); playing = ''; started = false;
  }
});
for (const [name, fn] of [
  ['live profile', () => engine.setChannelProfile(1)],
  ['role', () => engine.setClientRole(cfg.role === 'host' ? 1 : 2)],
  ['audio profile', () => engine.setAudioProfile(0, 0)],
  ['enable audio', () => engine.enableAudio()],
  ['microphone zero', () => engine.adjustRecordingSignalVolume(0)],
  ['initial mute', () => engine.muteLocalAudioStream(true)],
  ['local playback zero', () => engine.adjustPlaybackSignalVolume(0)],
  ['decoded levels', () => engine.enableAudioVolumeIndication(200, 1, false)],
]) if (!must(name, fn)) return;
const lines = readline.createInterface({ input: process.stdin });
lines.on('line', line => {
  let cmd; try { cmd = JSON.parse(line); } catch { return fatal('invalid command'); }
  if (cmd.cmd === 'stop') return stop();
  if (cmd.cmd !== 'play' || cfg.role !== 'host' || !joined || playing) return fatal('unexpected play command');
  playing = cmd.id; started = false;
  if (!must('keep microphone muted', () => engine.muteLocalAudioStream(true))) return;
  // loopback=false, replace=true, one cycle. No microphone audio is mixed in.
  if (!must('play generated file', () => engine.startAudioMixing(cmd.file, false, true, 1, 0))) return;
  timer = setTimeout(() => { if (!started) fatal('file never started'); }, 8000);
});
lines.on('close', () => stop());
process.on('SIGTERM', () => stop());
process.on('SIGINT', () => stop());
process.on('uncaughtException', () => fatal('worker exception'));
must('join', () => engine.joinChannel(cfg.token, cfg.channel, '', cfg.uid));
