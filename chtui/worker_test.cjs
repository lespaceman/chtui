const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

function worker(overrides = {}, stopMixing = () => 0, environment = {}) {
  const events = {}, input = {}, calls = [], output = [], removed = [], timers = [], mixStarts = [];
  const files = new Map(), modes = [], chunks = [];
  let now = 100000;
  const engine = new Proxy({}, { get: (_, name) => {
    if (name === 'onEvent') return (event, fn) => { events[event] = fn; };
    return (...args) => {
      calls.push([name, ...args]);
      if (name === 'stopAudioMixing') return stopMixing();
      if (name === 'startAudioMixing') mixStarts.push(now);
      if (name === 'setPluginParameter' && args[1] === 'off') chunks.length = 0;
      if (name === 'getPluginParameter') return chunks.length ? JSON.stringify(chunks.shift()) : '';
      if (name === 'getAudioRecordingDevices' || name === 'getAudioPlaybackDevices') return [{ deviceid: 'dev', devicename: 'Input' }];
      if (name === 'getCurrentAudioRecordingDevice' || name === 'getCurrentAudioPlaybackDevice') return 'dev';
      return 0;
    };
  }});
  const cfg = { addon: 'mock-agora', role: 'speaker', input: 'Input', logFile: '/private/tmp/mock/agora.log', transcriptPlugin: '/tmp/transcript.dylib', uid: 99, ...overrides };
  const context = {
    require: name => name === 'path' ? require('node:path') : name === 'fs' ? {
      unlinkSync: file => { removed.push(file); files.delete(file); },
      writeFileSync: (file,data,options) => { files.set(file,data); modes.push([file,options.mode]); },
      chmodSync: (file,mode) => modes.push([file,mode]),
      statSync: file => ({ size: files.get(file).length }),
      readFileSync: file => files.get(file),
    } : { NodeRtcEngine: function() { return engine; } },
    process: { env: { ...environment, CHTUI_WORKER_CFG: JSON.stringify(cfg) }, stdout: { write: s => output.push(JSON.parse(s.slice(2))) }, stdin: { on: (e,fn) => { input[e] = fn; } }, on: () => {}, exit: () => {} },
    Date: class extends Date { static now() { return now; } }, Buffer,
    setTimeout: (fn,ms) => { const timer={fn,ms,at:now+ms}; timers.push(timer); return timer; },
    clearTimeout: timer => { if(timer) timer.cleared=true; },
    setInterval: (fn,ms) => { const timer={fn,ms,at:now+ms,interval:true}; timers.push(timer); return timer; },
  };
  vm.runInNewContext(fs.readFileSync(__dirname+'/worker.cjs','utf8'),context);
  events.connectionStateChanged(3);
  events.joinchannel();
  const advance = ms => {
    const target=now+ms;
    while(true) {
      const next=timers.filter(t=>!t.cleared&&!t.fired&&t.at<=target).sort((a,b)=>a.at-b.at)[0];
      if(!next) break;
      now=next.at;
      if(next.interval) next.at+=next.ms; else next.fired=true;
      next.fn();
    }
    now=target;
  };
  advance(2000);
  return { events, calls, output, removed, timers, modes, files, chunks, advance, mixStarts, now: () => now, command: s => input.data(s+'\n') };
}
const play = (w,id='1') => w.command('greeting '+JSON.stringify({id,file:'/tmp/greeting-'+id+'.wav'}));

test('greeting is published once, with input preserved and no local feedback', () => {
  const w=worker(); play(w);
  assert.deepEqual(w.calls.find(c=>c[0]==='startAudioMixing'),['startAudioMixing','/tmp/greeting-1.wav',false,false,1,0]);
  assert(w.calls.some(c=>c[0]==='adjustAudioMixingPlayoutVolume' && c[1]===0));
  assert(w.calls.some(c=>c[0]==='adjustAudioMixingPublishVolume' && c[1]===100));
  w.events.audioMixingStateChanged(710,720);
  assert(w.output.some(e=>e.type==='greeting-started' && e.id==='1'));
  w.events.audioMixingStateChanged(713,723);
  assert(w.output.some(e=>e.type==='greeting-ended' && e.id==='1'));
  assert.deepEqual(w.removed,['/tmp/greeting-1.wav']);
});

test('debate workers silence the input and publish only generated voice', () => {
  const w = worker({ voiceOnly: true, input: '', listen: false, transcriptPlugin: '' });
  const silence = w.calls.findIndex(c => c[0] === 'adjustRecordingSignalVolume' && c[1] === 0);
  const join = w.calls.findIndex(c => c[0] === 'joinChannel');
  assert(silence >= 0 && silence < join);
  w.command('device Input');
  assert(!w.calls.some(c => c[0] === 'setAudioRecordingDevice'));
  play(w);
  assert.deepEqual(w.calls.find(c => c[0] === 'startAudioMixing'),
    ['startAudioMixing', '/tmp/greeting-1.wav', false, true, 1, 0]);
  w.events.audioMixingStateChanged(713, 723);
  assert(!w.output.some(e => e.type === 'greeting-ended'));
  w.events.audioMixingStateChanged(710, 720);
  w.events.audioMixingStateChanged(713, 723);
  assert(w.output.some(e => e.type === 'greeting-ended' && e.completed));
});

test('worker refuses overlapping playback and removes the rejected file', () => {
  const w=worker(); play(w); play(w,'2');
  assert.equal(w.calls.filter(c=>c[0]==='startAudioMixing').length,1);
  assert(w.output.some(e=>e.type==='greeting-error' && e.id==='2'));
  assert(w.removed.includes('/tmp/greeting-2.wav'));
});

for (const command of ['mute','role audience','greeting-stop','stop']) {
  test(command+' stops active greeting', () => {
    const w=worker(); play(w); w.command(command);
    assert(w.calls.some(c=>c[0]==='stopAudioMixing'));
    assert(w.removed.includes('/tmp/greeting-1.wav'));
    assert(w.output.some(e=>e.type==='greeting-ended'));
  });
}
for (const overrides of [{role:'audience'},{muted:true}]) {
  test('refuses greeting when '+JSON.stringify(overrides),()=> {
    const w=worker(overrides); play(w);
    assert(!w.calls.some(c=>c[0]==='startAudioMixing'));
    assert(w.output.some(e=>e.type==='greeting-error'));
  });
}
test('lost connection stops playback and blocks new greetings',()=>{
  const w=worker();play(w);w.events.connectionStateChanged(4);play(w,'2');
  assert.equal(w.calls.filter(c=>c[0]==='startAudioMixing').length,1);
  assert(w.calls.some(c=>c[0]==='stopAudioMixing'));
});
test('failed or stalled playback cleans up and reports failure',()=>{
  for(const stalled of [true,false]) {
    const w=worker();play(w);
    if(stalled) w.timers.find(t=>t.ms===22000).fn(); else w.events.audioMixingStateChanged(714,701);
    assert(w.output.some(e=>e.type==='greeting-error'));
    assert(w.removed.includes('/tmp/greeting-1.wav'));
  }
});

test('Aide replies get a longer bounded playback deadline',()=>{
  for(const [requested,expected] of [[37000,37000],[999999,52000],[-1,22000]]) {
    const w=worker();
    w.command('greeting '+JSON.stringify({id:'aide',file:'/tmp/aide.wav',timeout_ms:requested}));
    const timer=w.timers.find(t=>t.ms===expected);
    assert(timer);
    timer.fn();
    assert(w.output.some(e=>e.type==='greeting-error' && e.id==='aide'));
  }
});

const talk = (w,ms,speakers) => { for(let t=0;t<ms;t+=150) { w.events.audiovolumeindication(speakers); w.advance(150); } };

const playAide = (w, kind, options = {}) => w.command('greeting '+JSON.stringify({
  id: 'aide', file: '/tmp/aide.wav', kind, expires_ms: w.now() + 30000, ...options,
}));

test('a Aide reply still needs a full quiet gap in a busy room', () => {
  const w = worker();
  const speaker = [{uid:42,volume:60}];
  w.events.audiovolumeindication(speaker);
  playAide(w, 'direct');
  w.events.audioMixingStateChanged(710,720); // delayed start from a previous mix
  w.events.audioMixingStateChanged(713,723); // delayed completion from that mix
  assert(!w.output.some(e => e.type === 'greeting-started' || e.type === 'greeting-ended'));
  talk(w, 1800, speaker);
  w.advance(349); // The last report was 150 ms before talk() returned.
  assert(!w.calls.some(c => c[0] === 'startAudioMixing'));
  w.advance(1);
  assert.equal(w.calls.filter(c => c[0] === 'startAudioMixing').length, 1);
  assert(!w.output.some(e => e.type === 'greeting-started'));
  w.advance(20);
  w.events.audioMixingStateChanged(710,720);
  assert.equal(w.output.find(e => e.type === 'greeting-started').at_ms, w.now());
});

test('Aide floor and freshness deadlines drop audio without starting the mixer', () => {
  for (const [kind, freshness, wait, why] of [
    ['direct', 30000, 8000, 'floor'], ['chime', 30000, 2000, 'floor'],
    ['direct', 600, 600, 'freshness'],
  ]) {
    const w = worker();
    const speaker = [{uid:42,volume:60}];
    w.events.audiovolumeindication(speaker);
    const startedWaiting = w.now();
    playAide(w, kind, {expires_ms: startedWaiting + freshness});
    talk(w, Math.ceil(wait / 150) * 150, speaker);
    assert(!w.calls.some(c => c[0] === 'startAudioMixing' || c[0] === 'stopAudioMixing'));
    const error = w.output.find(e => e.type === 'greeting-error');
    assert.equal(error.why, why);
    assert.equal(error.at_ms, startedWaiting + wait);
    assert.deepEqual(w.removed, ['/tmp/aide.wav']);
  }
});

test('an expired Aide reply cannot begin in an empty room', () => {
  const w = worker();
  playAide(w, 'direct', {expires_ms: w.now()});
  assert(!w.calls.some(c => c[0] === 'startAudioMixing'));
  assert.equal(w.output.find(e => e.type === 'greeting-error').why, 'freshness');
});

test('a new request can clear a waiting chime without cutting off a playing chime', () => {
  const w = worker();
  w.events.audiovolumeindication([{uid:42,volume:60}]);
  playAide(w, 'chime');
  w.command('greeting-stop-waiting old');
  assert.deepEqual(w.removed, []);
  w.command('greeting-stop-waiting aide');
  w.advance(500);
  assert(!w.calls.some(c => c[0] === 'startAudioMixing'));
  assert.deepEqual(w.removed, ['/tmp/aide.wav']);
  playAide(w, 'chime');
  w.command('greeting-stop-waiting aide');
  assert.equal(w.calls.filter(c => c[0] === 'startAudioMixing').length, 1);
  assert(!w.calls.some(c => c[0] === 'stopAudioMixing'));
});

const continuousTalk = Array.from({length: 60}, (_, i) => i * 150);
const playbackReplays = [
  {name: 'quiet at handoff', kind: 'direct', activity: [], until: 500,
    legacy: {start: 0}, current: {start: 0}},
  {name: 'short pause before speech resumes', kind: 'direct',
    activity: [0, 150, 300, 450, 600, 750, 900, 1050, 1200, 1550, 1700, 1850], until: 2500,
    legacy: {start: 1450}, current: {start: 2350}},
  {name: 'no gap for a direct reply', kind: 'direct', activity: continuousTalk, until: 9000,
    legacy: {start: 1500}, current: {expiry: 8000}},
  {name: 'no gap for a chime', kind: 'chime', activity: continuousTalk, until: 9000,
    legacy: {start: 1500}, current: {expiry: 2000}},
];

for (const replay of playbackReplays) {
  test(`Aide playback replay compares both gates: ${replay.name}`, () => {
    for (const [policy, legacyFloor] of [['legacy', true], ['current', false]]) {
      const w = worker();
      const speaker = [{uid:42,volume:60}];
      const handoff = w.now();
      if (replay.activity[0] === 0) w.events.audiovolumeindication(speaker);
      playAide(w, replay.kind, {legacy_floor: legacyFloor});
      for (const at of replay.activity) {
        if (at === 0) continue;
        w.advance(handoff + at - w.now());
        w.events.audiovolumeindication(speaker);
      }
      w.advance(handoff + replay.until - w.now());
      const floorExpiry = w.output.find(e => e.type === 'greeting-error' && e.why === 'floor');
      const actual = {};
      if (w.mixStarts.length) actual.start = w.mixStarts[0] - handoff;
      if (floorExpiry) actual.expiry = floorExpiry.at_ms - handoff;
      assert.deepEqual(actual, replay[policy], policy);
    }
  });
}

test('faint voices and short interjections do not pause Aide',()=>{
  const w=worker(); play(w); w.advance(1000); w.events.audioMixingStateChanged(710,720);
  talk(w,5000,[{uid:42,volume:30}]);
  assert(!w.calls.some(c=>c[0]==='pauseAudioMixing'));
  for(let i=0;i<5;i++) { talk(w,900,[{uid:42,volume:120}]); w.advance(600); }
  assert(!w.calls.some(c=>c[0]==='pauseAudioMixing'));
  talk(w,1200,[{uid:0,volume:200,vad:1}]);
  assert(!w.calls.some(c=>c[0]==='pauseAudioMixing'));
});

test('voice waits for a short gap in speech and pauses on sustained remote speech',()=>{
  const w=worker();
  w.events.audiovolumeindication([{uid:42,volume:60,vad:0}]);
  play(w);
  w.advance(499);
  assert(!w.calls.some(c=>c[0]==='startAudioMixing'));
  w.advance(1);
  assert.equal(w.calls.filter(c=>c[0]==='startAudioMixing').length,1);
  w.events.audioMixingStateChanged(710,720);
  talk(w,4000,[{uid:42,volume:60,vad:0}]);
  assert(!w.calls.some(c=>c[0]==='pauseAudioMixing'));
  w.events.audiovolumeindication([{uid:42,volume:60,vad:0}]);
  assert(w.calls.some(c=>c[0]==='pauseAudioMixing'));
  assert(w.output.some(e=>e.type==='greeting-paused'));
  w.events.audioMixingStateChanged(711,0);
  w.advance(300);
  w.events.audiovolumeindication([{uid:43,volume:60,vad:0}]);
  w.advance(499);
  assert(!w.calls.some(c=>c[0]==='resumeAudioMixing'));
  w.advance(1);
  assert.equal(w.calls.filter(c=>c[0]==='resumeAudioMixing').length,1);
  assert(!w.removed.includes('/tmp/greeting-1.wav'));
  w.events.audioMixingStateChanged(713,723);
  assert(w.output.some(e=>e.type==='greeting-ended' && e.completed));
});

test('local VAD interrupts voice but the mixer volume and muted input do not',()=>{
  const w=worker(); play(w); w.events.audioMixingStateChanged(710,720);
  talk(w,3000,[{uid:0,volume:200,vad:0}]);
  assert(!w.calls.some(c=>c[0]==='pauseAudioMixing'));
  talk(w,4150,[{uid:0,volume:200,vad:1}]);
  assert(w.calls.some(c=>c[0]==='pauseAudioMixing'));
  w.command('mute');
  assert(w.output.some(e=>e.type==='greeting-ended' && !e.completed));
  w.advance(2000);
  assert(!w.calls.some(c=>c[0]==='resumeAudioMixing'));
});

test('in nonstop talk a reply cuts in after a few seconds, yielding only to speech that keeps going',()=>{
  const w=worker();
  w.events.audiovolumeindication([{uid:42,volume:50}]); play(w);
  talk(w,1350,[{uid:42,volume:50}]);
  assert(!w.calls.some(c=>c[0]==='startAudioMixing'));
  talk(w,150,[{uid:42,volume:50}]);
  assert.equal(w.calls.filter(c=>c[0]==='startAudioMixing').length,1);
  w.events.audioMixingStateChanged(710,720);
  talk(w,3850,[{uid:42,volume:50}]);
  assert(!w.calls.some(c=>c[0]==='pauseAudioMixing'));
  talk(w,300,[{uid:42,volume:50}]);
  assert(w.calls.some(c=>c[0]==='pauseAudioMixing'));
});

test('a paused reply still expires if the talk never stops',()=>{
  const w=worker(); play(w); w.events.audioMixingStateChanged(710,720);
  talk(w,181000,[{uid:42,volume:50}]);
  assert(!w.calls.some(c=>c[0]==='resumeAudioMixing'));
  assert(w.output.some(e=>e.type==='greeting-error' && e.message.includes('expired')));
});

test('faint background sound does not hold a reply back',()=>{
  const w=worker(); play(w);
  talk(w,900,[{uid:42,volume:25}]);
  assert.equal(w.calls.filter(c=>c[0]==='startAudioMixing').length,1);
});

test('in a busy room a reply takes a shorter gap after waiting a while',()=>{
  const w=worker();
  w.events.audiovolumeindication([{uid:42,volume:80}]); play(w);
  // talk() leaves 150ms after its last report, so these gaps are 450ms, then 350ms.
  talk(w,450,[{uid:42,volume:80}]); w.advance(300);
  assert(!w.calls.some(c=>c[0]==='startAudioMixing'));
  talk(w,450,[{uid:42,volume:80}]); w.advance(200);
  assert.equal(w.calls.filter(c=>c[0]==='startAudioMixing').length,1);
});

const captureCommands = w => w.calls.filter(c => c[0] === 'setPluginParameter').map(c => c[2]);

test('capture is opt-in and delivers separate participant IDs', () => {
  const w = worker();
  assert.deepEqual(captureCommands(w), []);
  w.command('transcript 1234');
  assert.deepEqual(captureCommands(w), ['on', 'local:on']);
  w.chunks.push({ uid: 42, started_ms: 100, data: 'remote' }, { uid: 0, started_ms: 120, data: 'local' }, { gap: true });
  w.advance(250);
  assert.deepEqual(w.output.filter(e => e.type === 'transcript-audio'), [
    { type: 'transcript-audio', id: '1234', uid: 42, started_ms: 100, data: 'remote' },
    { type: 'transcript-audio', id: '1234', uid: 99, started_ms: 120, data: 'local' },
  ]);
  assert(w.output.some(e => e.type === 'transcript-gap' && e.id === '1234'));
  w.command('transcript off');
  assert.equal(captureCommands(w).at(-1), 'off');
  w.chunks.push({ uid: 42, started_ms: 140, data: 'stale' });
  w.advance(1000);
  assert.equal(w.output.filter(e => e.type === 'transcript-audio').length, 2);
});

test('local capture excludes muted input and pauses for greetings', () => {
  const w = worker({ muted: true });
  w.command('transcript 88');
  assert.deepEqual(captureCommands(w), ['on']);
  w.command('unmute');
  assert.equal(captureCommands(w).at(-1), 'local:on');
  play(w);
  assert.equal(captureCommands(w).at(-1), 'local:off');
  w.advance(1000);
  for (let t = 0; t < 4150; t += 150) { w.events.audiovolumeindication([{ uid: 0, volume: 200, vad: 1 }]); w.advance(150); }
  assert.equal(captureCommands(w).at(-1), 'local:on');
  w.events.connectionStateChanged(4);
  assert.equal(captureCommands(w).at(-1), 'off');
  w.events.connectionStateChanged(3);
  assert.deepEqual(captureCommands(w).slice(-2), ['on', 'local:on']);
  assert.equal(w.output.filter(e => e.type === 'transcript-state' && e.on).length, 2);
  w.command('stop');
  assert.equal(captureCommands(w).at(-1), 'off');
});

test('local capture stays active for a spoken stop during a Aide reply', () => {
  const w = worker();
  w.command('transcript 88');
  playAide(w, 'direct');
  assert(w.calls.some(c => c[0] === 'startAudioMixing'));
  assert.deepEqual(captureCommands(w), ['on', 'local:on']);
  w.chunks.push({uid: 0, started_ms: w.now(), data: 'local-stop'});
  w.advance(250);
  assert(w.output.some(e => e.type === 'transcript-audio' && e.uid === 99 && e.data === 'local-stop'));
  w.events.audiovolumeindication([{uid: 0, volume: 255, vad: 0}]);
  assert.equal(w.output.at(-1).speaking, false);
  w.events.audiovolumeindication([{uid: 0, volume: 45, vad: 1}]);
  assert.equal(w.output.at(-1).speaking, true);
  w.command('greeting-stop');
  assert(w.output.some(e => e.type === 'greeting-ended' && e.why === 'stop_command'));
});

test('unavailable native capture reports the error without starting a mixed recorder', () => {
  const w = worker({ transcriptPlugin: '' });
  w.command('transcript 12');
  assert(w.output.some(e => e.type === 'transcript-state' && e.id === '12' && !e.on));
  assert.deepEqual(captureCommands(w), []);
  assert(!w.calls.some(c => c[0] === 'startAudioRecording'));
});

test('a failed SDK stop reports an error and tries to silence the mixer', () => {
  for (const stopMixing of [() => -1, () => { throw new Error('stop failed'); }]) {
    const w = worker({}, stopMixing);
    playAide(w, 'direct');
    w.command('greeting-stop');
    const result = w.output.find(e => e.id === 'aide' && e.why === 'stop_command');
    assert.equal(result.type, 'greeting-error');
    assert(w.calls.some(c => c[0] === 'adjustAudioMixingPublishVolume' && c[1] === 0));
  }
});

test('direct context replies start immediately and finish over sustained local and remote speech', () => {
  const w = worker();
  const remote = [{ uid: 14, volume: 100 }];
  w.events.audiovolumeindication(remote);
  playAide(w, 'direct', { context_profile: true });
  assert.deepEqual(w.mixStarts, [w.now()]);
  w.events.audioMixingStateChanged(710, 720);
  talk(w, 6000, remote);
  talk(w, 6000, [{ uid: 0, volume: 200, vad: 1 }]);
  assert(!w.output.some(e => e.type === 'greeting-paused'));
  assert(!w.output.some(e => e.type === 'greeting-ended'));
  w.events.audioMixingStateChanged(713, 723);
  assert(w.output.some(e => e.type === 'greeting-ended' && e.completed));
});

test('direct context playback honors explicit stop and rejects expired audio', () => {
  const w = worker();
  playAide(w, 'direct', { context_profile: true, expires_ms: w.now() });
  assert.equal(w.mixStarts.length, 0);
  assert(w.output.some(e => e.type === 'greeting-error' && e.why === 'freshness'));
  playAide(w, 'direct', { context_profile: true });
  w.events.audioMixingStateChanged(710, 720);
  w.command('greeting-stop');
  assert(w.output.some(e => e.type === 'greeting-ended' && e.why === 'stop_command'));
});

test('context chime-ins yield quickly when a speaker takes the floor', () => {
  const w = worker();
  playAide(w, 'chime', { context_profile: true });
  w.events.audioMixingStateChanged(710, 720);
  talk(w, 1200, [{ uid: 14, volume: 100 }]);
  assert(w.output.some(e => e.type === 'greeting-paused'));
  assert(w.output.some(e => e.type === 'greeting-ended' && e.why === 'floor_taken' && !e.completed));
});

test('a waiting reply can be cancelled by ID for revision', () => {
  const w = worker();
  w.events.audiovolumeindication([{ uid: 12, volume: 100 }]);
  w.command('greeting ' + JSON.stringify({
    id: 'revision', file: '/tmp/revision.wav', kind: 'direct',
    expires_ms: w.now() + 15000,
  }));
  w.command('greeting-stop-waiting revision');
  w.advance(1000);
  assert.equal(w.mixStarts.length, 0);
  assert(w.output.some(e => e.type === 'greeting-ended' && e.why === 'waiting_cancelled'));
});

test('context capture uses the fast endpoint and 100 ms drain', () => {
  const w = worker({}, undefined, { CHTUI_AIDE_PROFILE: 'context' });
  w.command('transcript 44');
  assert(captureCommands(w).includes('on:fast'));
  const before = w.calls.filter(c => c[0] === 'getPluginParameter' && c[2] === 'drain').length;
  w.advance(99);
  assert.equal(w.calls.filter(c => c[0] === 'getPluginParameter' && c[2] === 'drain').length, before);
  w.advance(1);
  assert.equal(w.calls.filter(c => c[0] === 'getPluginParameter' && c[2] === 'drain').length, before + 1);
});

test('context chime-ins wait for 300 ms of quiet and resume after yielding briefly', () => {
  const w = worker();
  const speech = () => w.events.audiovolumeindication([{ uid: 14, volume: 100 }]);
  speech();
  w.command('greeting ' + JSON.stringify({
    id: 'fast', file: '/tmp/fast.wav', kind: 'chime',
    context_profile: true, expires_ms: w.now() + 15000,
  }));
  w.advance(299);
  assert.equal(w.mixStarts.length, 0);
  w.advance(1);
  assert.equal(w.mixStarts.length, 1);
  w.events.audioMixingStateChanged(710, 720);
  speech();
  w.advance(150);
  speech();
  w.advance(150);
  speech();
  w.advance(149);
  speech();
  assert(!w.output.some(e => e.type === 'greeting-paused'));
  w.advance(1);
  speech();
  assert(w.output.some(e => e.type === 'greeting-paused'));
  w.advance(500);
  assert(w.output.some(e => e.type === 'greeting-resumed'));
});
