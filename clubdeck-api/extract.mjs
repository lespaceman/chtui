// Extracts every Clubhouse API call from the deobfuscated main-process code:
// path, HTTP method, where parameters go, parameter names, defaults and the app's function name.
import fs from 'node:fs';
const s = fs.readFileSync('src/main.deob.js', 'utf8');
const CALL = '_0x2bf958(';
const str = `(?:"((?:[^"\\\\]|\\\\.)*)"|'((?:[^'\\\\]|\\\\.)*)')`;
const key = (v) => `(?:\\[${str}\\])`;

// matching close bracket, string-aware
function closeOf(text, open) {
  const pairs = { '(': ')', '{': '}', '[': ']' };
  let depth = 0, q = null;
  for (let i = open; i < text.length; i++) {
    const c = text[i];
    if (q) { if (c === '\\') i++; else if (c === q) q = null; continue; }
    if (c === '"' || c === "'" || c === '`') q = c;
    else if (pairs[c]) depth++;
    else if (c === ')' || c === '}' || c === ']') { if (--depth === 0) return i; }
  }
  return -1;
}
function splitTop(text) {
  const out = []; let depth = 0, q = null, start = 0;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (q) { if (c === '\\') i++; else if (c === q) q = null; continue; }
    if (c === '"' || c === "'" || c === '`') q = c;
    else if ('({['.includes(c)) depth++;
    else if (')}]'.includes(c)) depth--;
    else if (c === ',' && depth === 0) { out.push(text.slice(start, i)); start = i + 1; }
  }
  out.push(text.slice(start));
  return out.map((x) => x.trim()).filter(Boolean);
}
const unq = (t) => { const m = t.match(new RegExp('^' + str + '$')); return m ? (m[1] ?? m[2]) : null; };

function infer(name, expr) {
  const e = expr.trim();
  const p = { name };
  if (e === '__FILE__') return { name, type: 'string', format: 'binary' };
  if (/\?0x1:0x0$|\?1:0$/.test(e)) return { name, type: 'integer', enum: [0, 1], arg: e.match(new RegExp(`^_0x[0-9a-f]+${key()}`))?.slice(1).find(Boolean) };
  const def = e.match(/\|\|(.+)$/)?.[1]?.trim() ?? (/^_0x[0-9a-f]+(\[|$)/.test(e) || /^\(/.test(e) ? null : e);
  const lit = (d) => {
    if (d == null) return;
    if (/^!0x0$|^!0$|^true$/.test(d)) return { type: 'boolean', default: true };
    if (/^!0x1$|^!1$|^false$/.test(d)) return { type: 'boolean', default: false };
    if (/^-?0x[0-9a-f]+$/i.test(d) || /^-?\d+$/.test(d)) return { type: 'integer', default: Number(d.replace(/^-0x/i, '-0x')) || parseInt(d) };
    if (/^-?\d*\.\d+$/.test(d)) return { type: 'number', default: Number(d) };
    if (unq(d) != null) return { type: 'string', default: unq(d) };
    if (d === 'null') return { nullable: true };
    if (/^\[/.test(d)) return { type: 'array' };
    if (/^\{/.test(d)) return { type: 'object' };
  };
  Object.assign(p, lit(def) || {});
  if (/^!!/.test(e)) p.type = 'boolean';
  if (!p.type) {
    if (/^(is_|should_|has_|can_|enable|disable|include_)|_enabled$|^(is|should)[A-Z]/.test(name)) p.type = 'boolean';
    else if (/(_ids|_users|topics|emails|phone_numbers|contacts|members|participants)$/.test(name)) p.type = 'array';
    else if (/(^|_)(user_id|club_id|topic_id|event_id|page|page_size|count|limit|offset|num_[a-z_]+|[a-z_]*_user_id)$/.test(name)) p.type = 'integer';
    else p.type = 'string';
  }
  // argument property this value is read from, e.g. opts["userId"]
  const src = e.match(new RegExp(`^!{0,2}_0x[0-9a-f]+${key()}`));
  if (src) p.arg = src[1] ?? src[2];
  if (def === 'null' && !src) p.fixed = null;
  return p;
}

// object literal or variable -> list of [key, expr]
function props(body, expr) {
  expr = expr.trim();
  if (expr.startsWith('{')) {
    const inner = expr.slice(1, closeOf(expr, 0));
    return splitTop(inner).flatMap((part) => {
      if (part.startsWith('...')) return [];
      const m = part.match(new RegExp(`^(?:${str}|([A-Za-z_$][\\w$]*))\\s*:(.*)$`, 's'));
      return m ? [[m[1] ?? m[2] ?? m[3], m[4]]] : [];
    });
  }
  if (!/^_0x[0-9a-f]+$/.test(expr)) return null;
  const out = [];
  const re = new RegExp(`(?:^|[,;{(\\s])${expr}${key()}=`, 'g');
  for (const m of body.matchAll(re)) {
    const start = m.index + m[0].length;
    const rest = body.slice(start);
    // value ends at the next top-level , or ;
    let depth = 0, q = null, i = 0;
    for (; i < rest.length; i++) {
      const c = rest[i];
      if (q) { if (c === '\\') i++; else if (c === q) q = null; continue; }
      if (c === '"' || c === "'" || c === '`') q = c;
      else if ('({['.includes(c)) depth++;
      else if (')}]'.includes(c)) { if (depth === 0) break; depth--; }
      else if ((c === ',' || c === ';') && depth === 0) break;
    }
    out.push([m[1] ?? m[2], rest.slice(0, i)]);
  }
  // plain assignment whose value contains object literals, e.g. X = cond ? {..} : {..}
  for (const m of body.matchAll(new RegExp(`(?:^|[,;{(\\s])${expr}=(?!=)`, 'g'))) {
    const rest = body.slice(m.index + m[0].length);
    let depth = 0, q = null, i = 0;
    for (; i < rest.length; i++) {
      const c = rest[i];
      if (q) { if (c === '\\') i++; else if (c === q) q = null; continue; }
      if (c === '"' || c === "'" || c === '`') q = c;
      else if (c === '{' && depth === 0 && (i === 0 || '?:'.includes(rest[i - 1]))) {
        const end = closeOf(rest, i);
        for (const kv of props(body, rest.slice(i, end + 1)) || []) if (!out.some((o) => o[0] === kv[0])) out.push(kv);
        i = end;
      } else if ('({['.includes(c)) depth++;
      else if (')}]'.includes(c)) { if (depth === 0) break; depth--; }
      else if ((c === ',' || c === ';') && depth === 0) break;
    }
  }
  // multipart form fields: X["append"]("name", value[, fileOptions])
  for (const m of body.matchAll(new RegExp(`${expr}\\[["']append["']\\]\\(`, 'g'))) {
    const open = m.index + m[0].length - 1;
    const a = splitTop(body.slice(open + 1, closeOf(body, open)));
    const name = unq(a[0]);
    if (name) out.push([name, a.length > 2 ? '__FILE__' : a[1]]);
  }
  // also `const X = {..}` / `var X = {..}` / alias `const X = Y`
  const decl = body.match(new RegExp(`(?:const|var|let)\\s+${expr}=(_0x[0-9a-f]+[,;])`));
  if (decl) {
    const at = decl.index + decl[0].length - decl[1].length;
    out.unshift(...(props(body, decl[1].slice(0, -1)) || []));
  }
  return out;
}

// public names: exported object mapping name -> function variable
const names = new Map();
for (const m of s.matchAll(new RegExp(`${str}:\\(\\)=>(_0x[0-9a-f]+)`, 'g'))) if (!names.has(m[3])) names.set(m[3], m[1] ?? m[2]);
for (const m of s.matchAll(new RegExp(`\\[${str}\\]=\\(\\)=>(_0x[0-9a-f]+)`, 'g'))) if (!names.has(m[3])) names.set(m[3], m[1] ?? m[2]);

const endpoints = [];
let from = 0;
for (;;) {
  const at = s.indexOf(CALL, from);
  if (at < 0) break;
  from = at + CALL.length;
  if (s.slice(at - 6, at) === 'const ') continue; // the helper's own definition
  const open = at + CALL.length - 1;
  const args = splitTop(s.slice(open + 1, closeOf(s, open)));
  const path = unq(args[0]);
  // enclosing function: nearest preceding `NAME=async`
  let head = at;
  do { head = s.lastIndexOf('async', head - 1); } while (head > 0 && !/^async(\(| _0x)/.test(s.slice(head, head + 12)));
  const fn = [...s.slice(Math.max(0, head - 400), head).matchAll(/(_0x[0-9a-f]+)=/g)].map((m) => m[1]).filter((n) => names.has(n)).pop();
  const body = s.slice(head, closeOf(s, open) + 1);
  const optProps = Object.fromEntries(props(body, args[1] || '{}') || []);
  const ep = { path, fn: names.get(fn) || null, method: 'GET', query: [], body: [], notes: [] };
  if (optProps.method) ep.method = unq(optProps.method.trim()) || ep.method;
  if (optProps.query) ep.query = (props(body, optProps.query) || []).map(([k, v]) => infer(k, v));
  if (optProps.body) {
    const b = props(body, optProps.body);
    if (/FormData|_preventBodySerialization/.test(body)) { ep.method = ep.method === 'GET' ? 'POST' : ep.method; ep.multipart = true; }
    else ep.method = 'POST';
    if (b && b.length) ep.body = b.filter(([k]) => k !== '_boundary').map(([k, v]) => infer(k, v));
    else if (!ep.multipart && optProps.body.trim() !== '{}') ep.notes.push('body is built dynamically; fields could not be read statically');
  }
  if (/\["userId"\]="\(null\)"|\['userId'\]="\(null\)"/.test(body)) ep.anonymousUserHeader = true;
  endpoints.push(ep);
}
// merge duplicate path+method (same endpoint called from several functions)
const merged = new Map();
for (const ep of endpoints) {
  const k = ep.method + ' ' + ep.path;
  const prev = merged.get(k);
  if (!prev) { merged.set(k, { ...ep, fns: ep.fn ? [ep.fn] : [] }); continue; }
  if (ep.fn && !prev.fns.includes(ep.fn)) prev.fns.push(ep.fn);
  for (const where of ['query', 'body']) for (const p of ep[where]) if (!prev[where].some((x) => x.name === p.name)) prev[where].push(p);
  prev.multipart ||= ep.multipart;
}
const list = [...merged.values()].sort((a, b) => a.path.localeCompare(b.path));
fs.writeFileSync('endpoints.json', JSON.stringify(list, null, 2));
const c = (f) => list.filter(f).length;
console.log(`calls=${endpoints.length} unique=${list.length} GET=${c((e) => e.method === 'GET')} POST=${c((e) => e.method === 'POST')} other=${c((e) => !['GET', 'POST'].includes(e.method))} multipart=${c((e) => e.multipart)} named=${c((e) => e.fns.length)} noParams=${c((e) => !e.query.length && !e.body.length)} dynamicBody=${c((e) => e.notes.length)}`);
