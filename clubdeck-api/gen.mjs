// Builds openapi.yaml, openapi.json and ENDPOINTS.md from endpoints.json (static extraction)
// plus capture.jsonl and logs/*.jsonl (live traffic, used only for shapes: no captured values are written out).
import fs from 'node:fs';
const endpoints = JSON.parse(fs.readFileSync('endpoints.json', 'utf8'));

// ---------- shapes from live traffic ----------
const typeOf = (v) => (v === null ? 'null' : Array.isArray(v) ? 'array' : Number.isInteger(v) ? 'integer' : typeof v);
function shape(v, depth = 0) {
  const t = typeOf(v);
  if (t === 'null') return { nullable: true };
  if (t === 'array') {
    const items = v.slice(0, 50).map((x) => shape(x, depth + 1)).reduce(mergeShape, null);
    return { type: 'array', items: items && Object.keys(items).length ? items : {} };
  }
  if (t === 'object') {
    if (depth > 6) return { type: 'object' };
    const keys = Object.keys(v);
    // maps keyed by ids are described once, not per key
    if (keys.length > 3 && keys.every((k) => /^\d+$/.test(k))) {
      return { type: 'object', additionalProperties: keys.slice(0, 20).map((k) => shape(v[k], depth + 1)).reduce(mergeShape, null) || {} };
    }
    const properties = {};
    for (const k of keys) properties[k] = shape(v[k], depth + 1);
    return { type: 'object', properties };
  }
  return { type: t === 'number' ? 'number' : t };
}
function mergeShape(a, b) {
  if (!a) return b;
  if (!b) return a;
  const out = { ...a };
  if (a.nullable || b.nullable) out.nullable = true;
  if (!a.type) return { ...b, ...(out.nullable ? { nullable: true } : {}) };
  if (!b.type) return out;
  if (a.type !== b.type) {
    if (new Set([a.type, b.type]).has('integer') && new Set([a.type, b.type]).has('number')) return { ...out, type: 'number' };
    return out.nullable ? { nullable: true } : {};
  }
  if (a.type === 'object') {
    if (a.properties || b.properties) {
      out.properties = { ...(a.properties || {}) };
      for (const [k, v] of Object.entries(b.properties || {})) out.properties[k] = mergeShape(out.properties[k], v);
    }
    if (a.additionalProperties || b.additionalProperties) out.additionalProperties = mergeShape(a.additionalProperties, b.additionalProperties);
  }
  if (a.type === 'array') out.items = mergeShape(a.items, b.items) || {};
  return out;
}

const seen = new Map(); // "METHOD /path" -> { calls, statuses, res, req, query }
// every capture: capture.jsonl plus each run in logs/
const captures = [fs.existsSync('capture.jsonl') ? 'capture.jsonl' : null,
  ...(fs.existsSync('logs') ? fs.readdirSync('logs').filter((f) => f.endsWith('.jsonl')).sort().map((f) => 'logs/' + f) : [])].filter(Boolean);
for (const file of captures) {
  for (const line of fs.readFileSync(file, 'utf8').split('\n').filter(Boolean)) {
    let r; try { r = JSON.parse(line); } catch { continue; }
    if (!r.url || !/clubhouseapi\.com\/api\//.test(r.url)) continue;
    const u = new URL(r.url);
    const k = `${r.method} ${u.pathname.replace(/^\/api/, '')}`;
    const s = seen.get(k) || { calls: 0, statuses: new Set(), res: null, req: null, query: new Set() };
    s.calls++;
    if (r.status) s.statuses.add(r.status);
    for (const q of u.searchParams.keys()) s.query.add(q);
    try { if (r.status === 200 && r.responseBody) s.res = mergeShape(s.res, shape(JSON.parse(r.responseBody))); } catch {}
    try { if (r.requestBody) s.req = mergeShape(s.req, shape(JSON.parse(r.requestBody))); } catch {}
    seen.set(k, s);
  }
}

// ---------- grouping ----------
const TAGS = [
  ['Auth', /phone_number_auth|logout|check_waitlist_status|refresh_token|check_for_update|record_action_trails|call_phone/],
  ['Houses', /social_club/],
  ['Clubs', /club/],
  ['Replays and clips', /replay|clip/],
  ['Rooms', /channel|active_ping|audience|speaker|moderator|raise_hands|welcome_room|room/],
  ['Events', /event/],
  ['Waves', /wave/],
  ['Chats', /chat|conversation|message|dm_|segment|share/],
  ['Notifications', /notification|activities|badges/],
  ['Topics', /topic|interest|language/],
  ['Search and discovery', /search|suggest|explore|feed|discover|online_friends|trending/],
  ['Users', /follow|block|profile|user|me$|invite|photo|name|bio|username|twitter|instagram|contacts|report|settings|mute|skintone/],
];
const tagOf = (path) => (TAGS.find(([, re]) => re.test(path)) || ['Other'])[0];
const words = (fn) => fn.replace(/([a-z0-9])([A-Z])/g, '$1 $2').replace(/([A-Z]+)([A-Z][a-z])/g, '$1 $2').toLowerCase();
const summary = (ep) => { const w = words(ep.fns[0] || ep.path.slice(1).replace(/_/g, ' ')); return w[0].toUpperCase() + w.slice(1); };

// ---------- OpenAPI ----------
function paramSchema(p, observed) {
  const s = {};
  if (p.type === 'array') { s.type = 'array'; s.items = observed?.items && Object.keys(observed.items).length ? observed.items : {}; }
  else if (p.type === 'object' && (!observed?.type || observed.type === 'object')) s.type = 'object';
  else s.type = observed?.type && ['string', 'integer', 'number', 'boolean'].includes(observed.type) ? observed.type : p.type;
  if (p.type === 'object' && observed?.type && observed.type !== 'object') s.type = observed.type;
  if (p.format) s.format = p.format;
  if (p.enum) s.enum = p.enum;
  if (p.nullable || observed?.nullable) s.nullable = true;
  if (p.default !== undefined && typeof p.default === s.type.replace('integer', 'number')) s.default = p.default;
  const notes = [];
  if (p.arg && p.arg !== p.name) notes.push(`Clubdeck argument \`${p.arg}\`.`);
  if (p.fixed === null) notes.push('Clubdeck always sends null.');
  if (notes.length) s.description = notes.join(' ');
  return s;
}

const overrides = fs.existsSync('overrides.json') ? JSON.parse(fs.readFileSync('overrides.json', 'utf8')) : {};
const GENERIC = { $ref: '#/components/schemas/GenericResponse' };
const paths = {};
const usedTags = new Set();
for (const ep of endpoints) {
  const k = `${ep.method} ${ep.path}`;
  const live = seen.get(k);
  const tag = tagOf(ep.path);
  usedTags.add(tag);
  const op = {
    operationId: ep.fns[0] || ep.path.slice(1),
    summary: summary(ep),
    tags: [tag],
  };
  const desc = [];
  if (ep.fns.length > 1) desc.push(`Also called by: ${ep.fns.slice(1).join(', ')}.`);
  if (ep.anonymousUserHeader) desc.push('Clubdeck sends `CH-UserID: (null)` on this call.');
  desc.push(live ? `Observed in live traffic (${live.calls} call${live.calls > 1 ? 's' : ''}, status ${[...live.statuses].join(', ')}); the response schema is inferred from those responses.`
                 : 'Not observed in live traffic; parameters come from the client code and the response schema is generic.');
  op.description = desc.join(' ');
  const query = [...ep.query];
  for (const q of live?.query || []) if (!query.some((p) => p.name === q)) query.push({ name: q, type: 'string' });
  if (query.length) op.parameters = query.map((p) => ({ name: p.name, in: 'query', required: false, schema: paramSchema(p) }));
  if (ep.method === 'POST') {
    const properties = {};
    for (const p of ep.body) properties[p.name] = paramSchema(p, live?.req?.properties?.[p.name]);
    for (const [name, sh] of Object.entries(live?.req?.properties || {})) if (!properties[name]) properties[name] = sh;
    const schema = { type: 'object', ...(Object.keys(properties).length ? { properties } : {}) };
    op.requestBody = { required: Object.keys(properties).length > 0, content: { [ep.multipart ? 'multipart/form-data' : 'application/json']: { schema } } };
  }
  op.responses = {
    200: { description: 'Success', content: { 'application/json': { schema: live?.res || GENERIC } } },
    default: { $ref: '#/components/responses/Error' },
  };
  if (/phone_number_auth|check_waitlist_status|check_for_update/.test(ep.path)) op.security = [];
  // hand-written documentation from overrides.json survives regeneration
  const ov = overrides[k];
  if (ov) {
    if (ov.summary) op.summary = ov.summary;
    if (ov.description) op.description = ov.description + ' ' + op.description;
    const media = op.requestBody && Object.values(op.requestBody.content)[0];
    for (const [name, extra] of Object.entries(ov.request || {})) {
      if (media) { media.schema.properties ||= {}; media.schema.properties[name] = { ...(media.schema.properties[name] || {}), ...extra }; }
    }
    if (ov.requestExample && media) media.example = ov.requestExample;
    const res = op.responses[200].content['application/json'].schema;
    if (!res.$ref) for (const [name, extra] of Object.entries(ov.response || {})) if (res.properties?.[name]) Object.assign(res.properties[name], extra);
  }
  paths[ep.path] = { ...(paths[ep.path] || {}), [ep.method.toLowerCase()]: op };
}

const spec = {
  openapi: '3.0.3',
  info: {
    title: 'Clubhouse API (as used by Clubdeck 2.6.5)',
    version: '2.6.5',
    description: [
      'Unofficial description of the private Clubhouse HTTP API, reconstructed from the Clubdeck 2.6.5 desktop client.',
      '',
      'Sources: every call site of the client\'s request helper in the main-process code (paths, methods, parameter names, defaults), plus live traffic for the endpoints the app called during capture (request and response shapes).',
      '',
      'Conventions:',
      '- Every call is GET with query parameters, or POST with a JSON body. File uploads use multipart/form-data.',
      '- Authentication is `Authorization: Token <token>`, issued by `/complete_phone_number_auth`.',
      '- Clubdeck sends these headers on every call: `CH-UserID`, `CH-DeviceId`, `CH-AppVersion`, `CH-AppBuild`, `CH-Languages`, `CH-Locale`, and an iPhone `User-Agent`.',
      '- Responses are JSON, normally with a boolean `success` field. Very large numeric ids (15+ digits) exceed JavaScript integer precision; Clubdeck converts them to strings before parsing.',
      '- No parameter is marked required, because the client code does not say which ones the server enforces.',
    ].join('\n'),
  },
  servers: [{ url: 'https://www.clubhouseapi.com/api' }],
  security: [{ token: [] }],
  tags: [...TAGS.map(([t]) => t), 'Other'].filter((t) => usedTags.has(t)).map((name) => ({ name })),
  paths,
  components: {
    securitySchemes: { token: { type: 'apiKey', in: 'header', name: 'Authorization', description: 'Format: `Token <auth token>`' } },
    parameters: {
      UserId: { name: 'CH-UserID', in: 'header', schema: { type: 'string' }, description: 'Numeric user id, or `(null)` when signed out.' },
      DeviceId: { name: 'CH-DeviceId', in: 'header', schema: { type: 'string', format: 'uuid' }, description: 'Upper-case UUID identifying the device.' },
      AppVersion: { name: 'CH-AppVersion', in: 'header', schema: { type: 'string' } },
      AppBuild: { name: 'CH-AppBuild', in: 'header', schema: { type: 'string' } },
      Languages: { name: 'CH-Languages', in: 'header', schema: { type: 'string', default: 'en-US' } },
      Locale: { name: 'CH-Locale', in: 'header', schema: { type: 'string', default: 'en_US' } },
    },
    schemas: {
      GenericResponse: { type: 'object', properties: { success: { type: 'boolean' } }, additionalProperties: true },
      Error: { type: 'object', properties: { success: { type: 'boolean' }, error_message: { type: 'string', nullable: true } }, additionalProperties: true },
    },
    responses: { Error: { description: 'Error', content: { 'application/json': { schema: { $ref: '#/components/schemas/Error' } } } } },
  },
};

// ---------- YAML ----------
const plainKey = /^[A-Za-z_$][A-Za-z0-9_$-]*$/;
const yKey = (k) => (plainKey.test(k) && !/^(true|false|null|yes|no|on|off|y|n)$/i.test(k) ? k : JSON.stringify(String(k)));
function yaml(v, ind = 0) {
  const pad = '  '.repeat(ind);
  if (v === null || typeof v !== 'object') return typeof v === 'string' ? JSON.stringify(v) : String(v);
  if (Array.isArray(v)) {
    if (!v.length) return '[]';
    return v.map((x) => (x && typeof x === 'object' && Object.keys(x).length
      ? `${pad}- ${yaml(x, ind + 1).trimStart()}` : `${pad}- ${yaml(x, ind + 1)}`)).join('\n');
  }
  const keys = Object.keys(v);
  if (!keys.length) return '{}';
  return keys.map((k) => {
    const x = v[k];
    const nested = x && typeof x === 'object' && Object.keys(x).length;
    return nested ? `${pad}${yKey(k)}:\n${yaml(x, ind + 1)}` : `${pad}${yKey(k)}: ${yaml(x, ind + 1)}`;
  }).join('\n');
}
fs.writeFileSync('openapi.json', JSON.stringify(spec, null, 2) + '\n');
fs.writeFileSync('openapi.yaml', yaml(spec) + '\n');

// ---------- endpoint list ----------
const md = ['# Clubdeck API inventory', '',
  `Clubdeck 2.6.5 calls ${endpoints.length} Clubhouse endpoints under \`https://www.clubhouseapi.com/api\`. Endpoints marked "live" were seen in captured traffic.`, ''];
for (const tag of spec.tags.map((t) => t.name)) {
  const rows = endpoints.filter((e) => tagOf(e.path) === tag);
  md.push(`## ${tag} (${rows.length})`, '', '| Method | Path | Client function | Parameters | Live |', '|---|---|---|---|---|');
  for (const e of rows) {
    const params = [...e.query.map((p) => p.name), ...e.body.map((p) => p.name + (p.format === 'binary' ? ' (file)' : ''))].join(', ');
    md.push(`| ${e.method} | \`${e.path}\` | ${e.fns.join(', ')} | ${params || 'none'} | ${seen.has(`${e.method} ${e.path}`) ? 'yes' : ''} |`);
  }
  md.push('');
}
md.push('## Other services the app calls', '',
  '| Host | What | Called from |', '|---|---|---|',
  '| `clubhouse.pubnubapi.com` | PubNub real-time channels: `/v2/subscribe/{sub_key}/{channels}/0` and `/v2/presence/sub-key/{sub_key}/channel/{channels}/heartbeat` | window, via Node |',
  '| `www.clubdeck.app` | Update checks: `/release/latest-mac.yml`, `/release/version.json`, `/release/notice.json` | main process |',
  '| `api2.amplitude.com` | Analytics: `POST /2/httpapi` | main process |',
  '| `d14u0p1qkech25.cloudfront.net` | Avatar and club images | window |',
  '| `open.spotify.com`, `mosaic.scdn.co` | Playlist page and cover art | window |', '');
fs.writeFileSync('ENDPOINTS.md', md.join('\n'));

const unknown = [...seen.keys()].filter((k) => !endpoints.some((e) => `${e.method} ${e.path}` === k));
console.log(`paths=${Object.keys(paths).length} operations=${endpoints.length} live=${endpoints.filter((e) => seen.has(`${e.method} ${e.path}`)).length}`);
console.log('tags:', spec.tags.map((t) => `${t.name}=${endpoints.filter((e) => tagOf(e.path) === t.name).length}`).join(' '));
if (unknown.length) console.log('seen live but not in client code:', unknown.join(', '));
