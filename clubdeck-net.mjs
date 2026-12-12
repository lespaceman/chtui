#!/usr/bin/env node
// Live request/response viewer for Clubdeck (or another Electron app).
//
// Relaunches the app with two debugging ports and prints every request and
// response as it happens, from all three places the app makes calls:
//   - the window's browser network stack (images, XHR, fetch, WebSockets)
//   - Node's http/https inside the window (PubNub)
//   - Node's http/https and Electron's net module in the main process (Clubhouse API)
//
// Needs Node 22+ (built-in WebSocket and fetch). No dependencies.
//
//   node clubdeck-net.mjs                      everything
//   node clubdeck-net.mjs --api                skip images, fonts, stylesheets, scripts
//   node clubdeck-net.mjs --filter clubhouseapi    only URLs containing the text
//   node clubdeck-net.mjs --save out.jsonl     also write full untruncated records
//
// Ctrl-C stops the viewer; the app keeps running.

import { spawnSync } from 'node:child_process';
import { createWriteStream } from 'node:fs';
import { parseArgs } from 'node:util';

const { values: opt } = parseArgs({
  options: {
    app: { type: 'string', default: 'Clubdeck' },
    port: { type: 'string', default: '9333' },
    'node-port': { type: 'string' },
    filter: { type: 'string' },
    api: { type: 'boolean', default: false },
    local: { type: 'boolean', default: false },
    full: { type: 'boolean', default: false },
    max: { type: 'string', default: '4000' },
    'no-headers': { type: 'boolean', default: false },
    'no-launch': { type: 'boolean', default: false },
    save: { type: 'string' },
    help: { type: 'boolean', short: 'h', default: false },
  },
});

if (opt.help) {
  console.log(`Usage: node clubdeck-net.mjs [options]

  --app <name>       app to watch (default: Clubdeck)
  --port <n>         DevTools port for the app's windows (default: 9333)
  --node-port <n>    inspector port for the app's main process (default: port + 1)
  --api              skip images, fonts, stylesheets, scripts and media
  --filter <text>    only URLs containing <text>
  --local            also show file:, data: and blob: loads
  --full             do not truncate bodies
  --max <chars>      truncate bodies after this many characters (default: 4000)
  --no-headers       hide request and response headers
  --no-launch        never quit or relaunch the app; fail if the ports are not open
  --save <file>      also append full records to <file> as JSON lines
`);
  process.exit(0);
}

const APP = opt.app;
const PORT = Number(opt.port);
const NODE_PORT = Number(opt['node-port'] ?? PORT + 1);
const MAX = opt.full ? Infinity : Number(opt.max);
const saveStream = opt.save ? createWriteStream(opt.save, { flags: 'a' }) : null;
const save = (o) => saveStream?.write(JSON.stringify({ time: new Date().toISOString(), ...o }) + '\n');

// ---------- output helpers ----------

const tty = process.stdout.isTTY;
const paint = (code) => (s) => (tty ? `\x1b[${code}m${s}\x1b[0m` : String(s));
const dim = paint('2');
const bold = paint('1');
const red = paint('31');
const green = paint('32');
const yellow = paint('33');
const cyan = paint('36');
const magenta = paint('35');

const now = () => new Date().toTimeString().slice(0, 8) + '.' + String(Date.now() % 1000).padStart(3, '0');
const info = (msg) => console.error(dim(`[${now()}] ${msg}`));
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function size(n) {
  if (n == null || n < 0) return '?';
  if (n < 1024) return `${n}B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)}KB`;
  return `${(n / 1024 / 1024).toFixed(1)}MB`;
}

const indent = (text, pad = '    ') => text.split('\n').map((l) => pad + l).join('\n');
const shortUrl = (u) => (u.length > 300 && !opt.full ? u.slice(0, 300) + '…' : u);

function formatBody(text) {
  if (text == null || text === '') return null;
  let out = text;
  const t = text.trimStart();
  if (t.startsWith('{') || t.startsWith('[')) {
    try { out = JSON.stringify(JSON.parse(text), null, 2); } catch {}
  }
  if (out.length > MAX) out = out.slice(0, MAX) + `\n… (${out.length - MAX} more chars, use --full)`;
  return out;
}

function printHeaders(headers) {
  if (opt['no-headers'] || !headers) return;
  for (const [k, v] of Object.entries(headers)) console.log(dim(`    ${k}: ${v}`));
}

const TEXTUAL = /json|text|xml|javascript|html|x-www-form-urlencoded|graphql|csv|event-stream/i;
const STATIC_TYPES = new Set(['Image', 'Font', 'Stylesheet', 'Script', 'Media', 'Document', 'Manifest']);
const LOCAL_URL = /^(file|data|blob|devtools|chrome-extension):/;

function wanted(url, type) {
  if (!opt.local && LOCAL_URL.test(url)) return false;
  if (opt.api && STATIC_TYPES.has(type)) return false;
  if (opt.filter && !url.includes(opt.filter)) return false;
  return true;
}

function statusColor(status) {
  if (status >= 500) return red;
  if (status >= 400) return yellow;
  if (status >= 300) return cyan;
  return green;
}

let counter = 0;

function printRequest(rec, label) {
  console.log(`${dim(now())} ${magenta('→')} ${bold(`#${rec.n}`)} ${bold(rec.method)} ${shortUrl(rec.url)} ${dim(label)}`);
  printHeaders(rec.headers);
  const body = formatBody(rec.postData);
  if (body) console.log(indent(body));
  console.log();
}

function printResponse(rec, status, headers, note, body) {
  const ms = Math.round(performance.now() - rec.start);
  const color = statusColor(status);
  console.log(
    `${dim(now())} ${color('←')} ${bold(`#${rec.n}`)} ${color(status)} ${rec.method} ${shortUrl(rec.url)} ${dim(`${ms}ms ${note}`)}`,
  );
  printHeaders(headers);
  if (body) console.log(indent(body));
  console.log();
}

function printFailure(rec, why) {
  console.log(`${dim(now())} ${red('✗')} ${bold(`#${rec.n}`)} ${rec.method} ${shortUrl(rec.url)} ${red(why)}\n`);
  save({ n: rec.n, source: rec.source, method: rec.method, url: rec.url, error: why });
}

// ---------- hook injected into the app's Node runtimes ----------
// Runs inside the app (main process and windows). Wraps http/https and
// Electron's net module and reports each call through the __netlog binding.

const NODE_HOOK = `(function () {
  var g = globalThis;
  if (g.__netHook) return 'already installed';
  var req = typeof require === 'function' ? require
    : (typeof process !== 'undefined' && process.mainModule ? process.mainModule.require.bind(process.mainModule) : null);
  if (!req) return 'no require';
  g.__netHook = true;
  var seq = 0, LIMIT = 20 * 1024 * 1024;
  var zlib = req('zlib');
  var TEXT = /json|text|xml|javascript|html|x-www-form-urlencoded|graphql|csv|event-stream/i;
  function send(o) {
    try {
      var s = JSON.stringify(o);
      if (typeof g.__netlog === 'function') g.__netlog(s);
    } catch (e) {}
  }
  function buf(c, enc) {
    try { return Buffer.isBuffer(c) ? c : Buffer.from(c, typeof enc === 'string' ? enc : undefined); } catch (e) { return Buffer.alloc(0); }
  }
  function flat(h) {
    var o = {};
    for (var k in (h || {})) o[k] = Array.isArray(h[k]) ? h[k].join(', ') : String(h[k]);
    return o;
  }
  function describe(scheme, args, r) {
    var first = args[0], o = {};
    for (var i = 0; i < args.length; i++) if (args[i] && typeof args[i] === 'object' && !(args[i] instanceof URL)) { o = args[i]; break; }
    var url;
    if (typeof first === 'string' || first instanceof URL) url = String(first);
    else if (o.url) url = String(o.url);
    else {
      var proto = (o.protocol || scheme + ':');
      var host = o.hostname || o.host || (r && r.host) || 'localhost';
      var port = o.port && String(o.port) !== '443' && String(o.port) !== '80' ? ':' + o.port : '';
      url = proto + '//' + host + port + ((r && r.path) || o.path || '/');
    }
    return { url: url, method: String((r && r.method) || o.method || 'GET').toUpperCase() };
  }
  function track(kind, scheme, r, args, selfDecoding) {
    var id = ++seq, chunks = [], sent = false;
    function report() {
      if (sent) return; sent = true;
      var d = describe(scheme, args, r), headers = {};
      try { headers = flat(r.getHeaders ? r.getHeaders() : {}); } catch (e) {}
      var body = Buffer.concat(chunks);
      send({ k: 'req', id: id, kind: kind, method: d.method, url: d.url, headers: headers, body: body.length ? body.toString('utf8') : null });
    }
    var write = r.write, end = r.end, emit = r.emit;
    r.write = function (c, enc) { if (c && typeof c !== 'function') chunks.push(buf(c, enc)); return write.apply(this, arguments); };
    r.end = function (c, enc) { if (c && typeof c !== 'function') chunks.push(buf(c, enc)); report(); return end.apply(this, arguments); };
    r.emit = function (ev, res) {
      try {
        if (ev === 'response' && res) { report(); watch(res); }
        else if (ev === 'error') { report(); send({ k: 'err', id: id, error: String((res && res.message) || res) }); }
        else if (ev === 'abort') { report(); send({ k: 'err', id: id, error: 'aborted' }); }
      } catch (e) {}
      return emit.apply(this, arguments);
    };
    function watch(res) {
      var parts = [], total = 0, done = false;
      function finish() {
        if (done) return; done = true;
        var headers = flat(res.headers), raw = Buffer.concat(parts), out = raw;
        var enc = String(headers['content-encoding'] || '').toLowerCase();
        if (!selfDecoding && raw.length) {
          try {
            if (enc === 'gzip') out = zlib.gunzipSync(raw);
            else if (enc === 'deflate') out = zlib.inflateSync(raw);
            else if (enc === 'br') out = zlib.brotliDecompressSync(raw);
          } catch (e) { out = raw; }
        }
        var type = String(headers['content-type'] || '');
        var text = TEXT.test(type) || !type;
        send({ k: 'res', id: id, status: res.statusCode, headers: headers, size: total, truncated: total > LIMIT,
               body: out.length ? out.toString(text ? 'utf8' : 'base64') : null, base64: !text });
      }
      var push = res.push, remit = res.emit;
      if (typeof push === 'function') {
        res.push = function (c, enc) {
          try {
            if (c === null) finish();
            else if (c) { var b = buf(c, enc); total += b.length; if (total <= LIMIT) parts.push(b); }
          } catch (e) {}
          return push.apply(this, arguments);
        };
      }
      res.emit = function (ev, c) {
        try {
          if (typeof push !== 'function' && ev === 'data' && c) { var b = buf(c); total += b.length; if (total <= LIMIT) parts.push(b); }
          if (ev === 'end' || ev === 'close' || ev === 'aborted') finish();
        } catch (e) {}
        return remit.apply(this, arguments);
      };
    }
  }
  var hooked = [];
  ['http', 'https'].forEach(function (name) {
    try {
      var m = req(name), orig = m.request;
      m.request = function () {
        var r = orig.apply(this, arguments);
        try { track('node:' + name, name, r, arguments, false); } catch (e) {}
        return r;
      };
      m.get = function () { var r = m.request.apply(this, arguments); r.end(); return r; };
      hooked.push(name);
    } catch (e) {}
  });
  try {
    var net = req('electron').net;
    if (net && typeof net.request === 'function') {
      var origNet = net.request;
      net.request = function () {
        var r = origNet.apply(this, arguments);
        try { track('electron:net', 'https', r, arguments, true); } catch (e) {}
        return r;
      };
      hooked.push('electron.net');
    }
  } catch (e) {}
  return 'hooked ' + hooked.join(', ');
})()`;

// ---------- launching the app with debugging ports ----------

function portOwner(port) {
  const r = spawnSync('lsof', ['-nP', `-iTCP:${port}`, '-sTCP:LISTEN', '-Fc'], { encoding: 'utf8' });
  const line = (r.stdout || '').split('\n').find((l) => l.startsWith('c'));
  return line ? line.slice(1) : null;
}

const ownedByApp = (owner) => !!owner && APP.startsWith(owner.slice(0, APP.length));
const appRunning = () => spawnSync('pgrep', ['-x', APP]).status === 0;

async function getJson(port, path) {
  const r = await fetch(`http://127.0.0.1:${port}${path}`, { signal: AbortSignal.timeout(1500) });
  return r.json();
}
const up = (port) => getJson(port, '/json/version').then(() => true, () => false);

async function ensureApp() {
  const owners = [portOwner(PORT), portOwner(NODE_PORT)];
  if (owners.every(ownedByApp) && (await up(PORT)) && (await up(NODE_PORT))) {
    info(`${APP} is already running with debugging ports ${PORT} and ${NODE_PORT}; attaching.`);
    return;
  }
  for (const [i, owner] of owners.entries()) {
    if (owner && !ownedByApp(owner)) {
      const flag = i === 0 ? '--port' : '--node-port';
      console.error(red(`Port ${i === 0 ? PORT : NODE_PORT} is in use by "${owner}". Pick another with ${flag}.`));
      process.exit(1);
    }
  }
  if (opt['no-launch']) {
    console.error(red(`${APP} is not running with debugging ports ${PORT} and ${NODE_PORT}, and --no-launch was given.`));
    process.exit(1);
  }
  if (appRunning()) {
    info(`Quitting ${APP} so it can be relaunched with debugging ports…`);
    spawnSync('osascript', ['-e', `quit app "${APP}"`]);
    for (let i = 0; i < 50 && appRunning(); i++) await sleep(200);
    if (appRunning()) {
      spawnSync('pkill', ['-x', APP]);
      for (let i = 0; i < 25 && appRunning(); i++) await sleep(200);
    }
    if (appRunning()) {
      console.error(red(`Could not quit ${APP}. Quit it by hand and run this again.`));
      process.exit(1);
    }
  }
  info(`Launching ${APP} with --remote-debugging-port=${PORT} --inspect=${NODE_PORT}…`);
  const r = spawnSync('open', ['-a', APP, '--args', `--remote-debugging-port=${PORT}`, `--inspect=${NODE_PORT}`], { encoding: 'utf8' });
  if (r.status !== 0) {
    console.error(red(`Could not launch ${APP}: ${r.stderr.trim()}`));
    process.exit(1);
  }
}

// ---------- DevTools protocol plumbing ----------

function connect(url, onEvent, onClose) {
  const ws = new WebSocket(url);
  const pending = new Map();
  let msgId = 0;
  const send = (method, params = {}) =>
    new Promise((resolve, reject) => {
      if (ws.readyState !== WebSocket.OPEN) return reject(new Error('not connected'));
      const id = ++msgId;
      pending.set(id, { resolve, reject });
      ws.send(JSON.stringify({ id, method, params }));
    });
  ws.onmessage = (ev) => {
    const msg = JSON.parse(ev.data);
    if (msg.id) {
      const p = pending.get(msg.id);
      pending.delete(msg.id);
      if (!p) return;
      if (msg.error) p.reject(new Error(msg.error.message));
      else p.resolve(msg.result);
      return;
    }
    Promise.resolve()
      .then(() => onEvent(msg.method, msg.params))
      .catch((e) => info(`handler error in ${msg.method}: ${e.message}`));
  };
  ws.onclose = () => {
    for (const p of pending.values()) p.reject(new Error('target closed'));
    pending.clear();
    onClose();
  };
  ws.onerror = () => {};
  return { send, opened: new Promise((resolve) => (ws.onopen = resolve)) };
}

// Calls reported by the injected hook (Node http/https, Electron net).
function nodeEvents(where) {
  const calls = new Map();
  return (payload) => {
    let e;
    try { e = JSON.parse(payload); } catch { return; }
    if (e.k === 'req') {
      if (!wanted(e.url, 'Node')) return;
      const rec = { n: ++counter, source: `${e.kind} (${where})`, method: e.method, url: e.url, headers: e.headers, postData: e.body, start: performance.now() };
      calls.set(e.id, rec);
      printRequest(rec, rec.source);
      return;
    }
    const rec = calls.get(e.id);
    if (!rec) return;
    calls.delete(e.id);
    if (e.k === 'err') return printFailure(rec, e.error);
    if (e.k === 'res') {
      const type = e.headers['content-type'] || '';
      const body = e.base64 ? (e.body ? dim(`<binary, ${size(e.size)}>`) : null) : formatBody(e.body);
      printResponse(rec, e.status, e.headers, `${type} ${size(e.size)}${e.truncated ? ' (capture truncated)' : ''}`, body);
      save({
        n: rec.n, source: rec.source, method: rec.method, url: rec.url, requestHeaders: rec.headers, requestBody: rec.postData ?? null,
        status: e.status, responseHeaders: e.headers, durationMs: Math.round(performance.now() - rec.start),
        responseBody: e.body, responseBodyBase64: e.base64,
      });
    }
  };
}

async function installHook(session, where) {
  await session.send('Runtime.enable');
  await session.send('Runtime.addBinding', { name: '__netlog' });
  const r = await session.send('Runtime.evaluate', { expression: NODE_HOOK, includeCommandLineAPI: true, returnByValue: true });
  if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text);
  info(`Node hook in ${where}: ${r.result.value}`);
}

// ---------- main process (Node inspector) ----------

let mainAttached = false;

async function attachMain(target) {
  mainAttached = true;
  const onNode = nodeEvents('main');
  const session = connect(
    target.webSocketDebuggerUrl,
    (method, p) => { if (method === 'Runtime.bindingCalled' && p.name === '__netlog') onNode(p.payload); },
    () => { mainAttached = false; },
  );
  await session.opened;
  try {
    await installHook(session, 'main process');
  } catch (e) {
    info(`Could not hook the main process: ${e.message}`);
  }
}

// ---------- windows, webviews, workers (Chromium DevTools) ----------

const attached = new Set();

async function attachPage(target) {
  attached.add(target.id);
  const label = target.type === 'page' ? '' : ` [${target.type}]`;
  const requests = new Map();
  const sockets = new Map();
  const onNode = nodeEvents('window');

  async function finish(rec, encodedLength) {
    const response = rec.response;
    if (!response) return;
    let body = null;
    let base64 = false;
    let shown;
    try {
      const r = await session.send('Network.getResponseBody', { requestId: rec.requestId });
      body = r.body;
      base64 = r.base64Encoded;
      if (base64 && TEXTUAL.test(response.mimeType || '')) shown = formatBody(Buffer.from(body, 'base64').toString('utf8'));
      else if (base64) shown = dim(`<binary, ${size(Buffer.byteLength(body, 'base64'))}>`);
      else shown = formatBody(body);
    } catch {
      shown = dim('(no body available)');
    }
    printResponse(rec, response.status, response.headers, `${response.mimeType || ''} ${size(encodedLength)}`, shown);
    save({
      n: rec.n, source: rec.source, method: rec.method, url: rec.url, requestHeaders: rec.headers, requestBody: rec.postData ?? null,
      status: response.status, responseHeaders: response.headers, durationMs: Math.round(performance.now() - rec.start),
      responseBody: body, responseBodyBase64: base64,
    });
  }

  function frame(p, arrow) {
    const s = sockets.get(p.requestId);
    if (!s) return;
    const r = p.response;
    const data = r.opcode === 1 ? formatBody(r.payloadData) : dim(`<binary frame, ${size(Buffer.byteLength(r.payloadData, 'base64'))}>`);
    console.log(`${dim(now())} ${(arrow === '→' ? magenta : green)(arrow)} ${bold(`#${s.n}`)} WS frame`);
    console.log(indent(data ?? '') + '\n');
    save({ n: s.n, source: 'WebSocket', url: s.url, direction: arrow === '→' ? 'sent' : 'received', opcode: r.opcode, data: r.payloadData });
  }

  const handlers = {
    'Runtime.bindingCalled'(p) {
      if (p.name === '__netlog') onNode(p.payload);
    },
    async 'Network.requestWillBeSent'(p) {
      const prev = requests.get(p.requestId);
      if (prev && p.redirectResponse) printResponse(prev, p.redirectResponse.status, p.redirectResponse.headers, 'redirect', null);
      const type = p.type || 'Other';
      if (!wanted(p.request.url, type)) return;
      const rec = {
        n: ++counter, source: `${type}${label}`, requestId: p.requestId, method: p.request.method, url: p.request.url,
        headers: p.request.headers, postData: p.request.postData, start: performance.now(),
      };
      requests.set(p.requestId, rec);
      if (rec.postData == null && p.request.hasPostData) {
        try { rec.postData = (await session.send('Network.getRequestPostData', { requestId: p.requestId })).postData; } catch {}
      }
      printRequest(rec, rec.source);
    },
    'Network.responseReceived'(p) {
      const rec = requests.get(p.requestId);
      if (rec) rec.response = p.response;
    },
    async 'Network.loadingFinished'(p) {
      const rec = requests.get(p.requestId);
      if (!rec) return;
      requests.delete(p.requestId);
      await finish(rec, p.encodedDataLength);
    },
    'Network.loadingFailed'(p) {
      const rec = requests.get(p.requestId);
      if (!rec) return;
      requests.delete(p.requestId);
      printFailure(rec, p.canceled ? 'canceled' : p.errorText || 'failed');
    },
    'Network.webSocketCreated'(p) {
      if (!wanted(p.url, 'WebSocket')) return;
      const s = { n: ++counter, url: p.url };
      sockets.set(p.requestId, s);
      console.log(`${dim(now())} ${magenta('⇄')} ${bold(`#${s.n}`)} ${bold('WS open')} ${p.url}${dim(label)}\n`);
    },
    'Network.webSocketFrameSent'(p) { frame(p, '→'); },
    'Network.webSocketFrameReceived'(p) { frame(p, '←'); },
    'Network.webSocketClosed'(p) {
      const s = sockets.get(p.requestId);
      if (!s) return;
      sockets.delete(p.requestId);
      console.log(`${dim(now())} ${magenta('⇄')} ${bold(`#${s.n}`)} WS closed ${s.url}\n`);
    },
    'Network.eventSourceMessageReceived'(p) {
      const rec = requests.get(p.requestId);
      if (!rec) return;
      console.log(`${dim(now())} ${green('←')} ${bold(`#${rec.n}`)} SSE ${p.eventName || 'message'}`);
      console.log(indent(formatBody(p.data) ?? '') + '\n');
    },
  };

  const session = connect(
    target.webSocketDebuggerUrl,
    (method, params) => handlers[method]?.(params),
    () => attached.delete(target.id),
  );
  await session.opened;
  try {
    await session.send('Network.enable', { maxTotalBufferSize: 200 * 1024 * 1024, maxResourceBufferSize: 50 * 1024 * 1024 });
    info(`Attached to ${target.type}: ${target.title || target.url}`);
  } catch (e) {
    info(`Could not capture ${target.type} ${target.url}: ${e.message}`);
    return;
  }
  // Windows with Node integration make some calls through Node's http/https,
  // which the browser network log never sees. Hook those too, now and after reloads.
  try {
    const probe = await session.send('Runtime.evaluate', { expression: 'typeof require === "function" && typeof process === "object"', returnByValue: true });
    if (probe.result.value) {
      await session.send('Page.addScriptToEvaluateOnNewDocument', { source: NODE_HOOK }).catch(() => {});
      await installHook(session, `${target.type} ${target.title || ''}`.trim());
    }
  } catch (e) {
    info(`Could not hook Node in ${target.type}: ${e.message}`);
  }
}

// ---------- main loop ----------

await ensureApp();
info(`Watching ${APP}. Ctrl-C to stop (the app keeps running).`);

process.on('SIGINT', () => {
  saveStream?.end();
  process.exit(0);
});

let seen = false;
let misses = 0;
const started = Date.now();
for (;;) {
  let alive = false;
  try {
    for (const t of await getJson(PORT, '/json/list')) {
      if (t.webSocketDebuggerUrl && !attached.has(t.id)) attachPage(t).catch((e) => info(`attach failed: ${e.message}`));
    }
    alive = true;
  } catch {}
  if (!mainAttached) {
    try {
      const [t] = await getJson(NODE_PORT, '/json/list');
      if (t?.webSocketDebuggerUrl) attachMain(t).catch((e) => info(`attach failed: ${e.message}`));
      alive = true;
    } catch {}
  }
  if (alive) {
    seen = true;
    misses = 0;
  } else if (seen && ++misses >= 10) {
    info(`${APP} closed. Stopping.`);
    saveStream?.end();
    process.exit(0);
  } else if (!seen && Date.now() - started > 30000) {
    console.error(red(`${APP} never opened its debugging ports. It may block these flags.`));
    process.exit(1);
  }
  await sleep(seen && mainAttached ? 500 : 50);
}
