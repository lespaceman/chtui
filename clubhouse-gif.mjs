#!/usr/bin/env node
// Show a GIF on your avatar in a Clubhouse room, from the command line.
//
// It is one API call with the login Clubdeck already has, so it does not touch
// a running clubhouse-stream.mjs: the stream and the room carry on as they are.
//
//   node clubhouse-gif.mjs https://giphy.com/gifs/growthx-EIzlcxzGuqjhBVcnbD
//   node clubhouse-gif.mjs EIzlcxzGuqjhBVcnbD            a bare Giphy id works too
//   node clubhouse-gif.mjs                               list the GIFs you have used before
//   node clubhouse-gif.mjs 2                             show number 2 from that list again
//   node clubhouse-gif.mjs <gif> --hold                  re-send it each time it expires, until Ctrl-C
//   node clubhouse-gif.mjs <gif> --channel aaaa1111      a room other than the one being streamed
//   node clubhouse-gif.mjs <gif> --dry-run               show what would be sent, send nothing

import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { homedir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseArgs } from 'node:util';

const { values: opt, positionals } = parseArgs({
  allowPositionals: true,
  options: {
    channel: { type: 'string' },
    'channel-id': { type: 'string' },
    hold: { type: 'boolean', default: false },
    list: { type: 'boolean', default: false },
    'dry-run': { type: 'boolean', default: false },
    profile: { type: 'string', default: join(homedir(), 'Library/Application Support/Clubdeck/profile.json') },
    help: { type: 'boolean', short: 'h', default: false },
  },
});

const HISTORY_FILE = join(dirname(fileURLToPath(import.meta.url)), '.cache', 'gif-history.json');
function loadHistory() {
  try { return JSON.parse(readFileSync(HISTORY_FILE, 'utf8')).sort((a, b) => (b.lastUsed || '').localeCompare(a.lastUsed || '')); } catch { return []; }
}
const history = loadHistory();
function printHistory() {
  if (!history.length) return console.log('No GIFs used yet.');
  console.log('GIFs you have used, most recent first:');
  history.forEach((g, i) => console.log(`  ${String(i + 1).padStart(2)}  ${g.id.padEnd(20)} ${g.title || ''}${g.count > 1 ? `  (${g.count} times)` : ''}`));
  console.log('\nShow one again with: node clubhouse-gif.mjs <number>');
}

if (!opt.help && (opt.list || !positionals.length)) {
  printHistory();
  if (!history.length) console.log('Add one with: node clubhouse-gif.mjs <giphy link or id>   (--help for options)');
  process.exit(0);
}

if (opt.help || positionals.length !== 1) {
  console.log(`Usage: node clubhouse-gif.mjs <giphy link, id, or number from the list> [options]

  (no arguments)     list the GIFs you have used before, numbered (also --list)

  --channel <id>     room to show it in (also --channel-id).
                     Default: the room a running clubhouse-stream.mjs is streaming to
  --hold             keep the GIF up: send it again each time it expires, until Ctrl-C
  --dry-run          print the room and GIF id, send nothing
  --profile <file>   Clubdeck profile.json holding the login

A GIF shows for about 30 seconds. Copy the link from giphy.com (Share > Copy GIF link).
`);
  process.exit(opt.help ? 0 : 1);
}

const stamp = () => new Date().toTimeString().slice(0, 8);
const say = (msg) => console.log(`[${stamp()}] ${msg}`);
const die = (msg) => { console.error(`[${stamp()}] error: ${msg}`); process.exit(1); };
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// giphy.com/gifs/some-words-<id>, giphy.com/embed/<id>, media.giphy.com/media/<id>/giphy.gif, or the id itself.
function giphyId(input) {
  const text = input.trim();
  if (/^[A-Za-z0-9]+$/.test(text)) return text;
  let url;
  try { url = new URL(text); } catch { return null; }
  if (!/(^|\.)giphy\.com$/.test(url.hostname)) return null;
  const parts = url.pathname.split('/').filter(Boolean);
  const id = parts[0] === 'media' ? parts[parts.length - 2] : parts[parts.length - 1]?.split('-').pop();
  return id && /^[A-Za-z0-9]+$/.test(id) ? id : null;
}

// The native stream worker carries its room in its environment; read it from there.
function streamingChannels() {
  let out = '';
  try { out = execFileSync('ps', ['eww', '-axo', 'command='], { encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 }); } catch { return []; }
  const found = new Set();
  for (const m of out.matchAll(/CLUBHOUSE_STREAM_CFG=\{[^}]*?"channel":"([^"]+)"/g)) found.add(m[1]);
  return [...found];
}

const picked = /^\d{1,3}$/.test(positionals[0]) ? history[Number(positionals[0]) - 1] : null;
if (/^\d{1,3}$/.test(positionals[0]) && !picked) die(`no GIF number ${positionals[0]} in the list (it has ${history.length}).`);
const gif = picked ? picked.id : giphyId(positionals[0]);
if (!gif) die(`"${positionals[0]}" is not a Giphy link or id.`);

let channel = opt.channel || opt['channel-id'];
if (!channel) {
  const running = streamingChannels();
  if (running.length === 1) channel = running[0];
  else if (!running.length) die('no running clubhouse-stream.mjs found (only its native engine can be detected). Pass --channel <id>.');
  else die(`several streams are running (${running.join(', ')}). Pass --channel <id>.`);
}

if (!existsSync(opt.profile)) die(`no Clubdeck login found at ${opt.profile}. Log in to Clubdeck first.`);
const profile = JSON.parse(readFileSync(opt.profile, 'utf8'));
const authToken = profile.token || profile.tokens?.auth;
if (!authToken || !profile.userId) die('the Clubdeck profile has no login token. Log in to Clubdeck first.');

if (opt['dry-run']) {
  say(`Would show GIF ${gif}${picked?.title ? ` (${picked.title})` : ''} in room ${channel} as user ${profile.userId}${opt.hold ? ', re-sending until Ctrl-C' : ''}.`);
  process.exit(0);
}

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

async function sendGif() {
  const res = await fetch(`${API}/gif_reaction`, {
    method: 'POST', headers: HEADERS, signal: AbortSignal.timeout(20000),
    body: JSON.stringify({ giphy_id: gif, channel, user_id: profile.userId, action: 'gif_reaction' }),
  });
  const text = await res.text();
  let json;
  try { json = JSON.parse(text); } catch { json = null; }
  if (!res.ok || !json || json.success === false) {
    throw new Error(`gif_reaction failed (HTTP ${res.status}): ${json?.error_message || json?.detail || text.slice(0, 200)}`);
  }
  return json.display_time_s || 30;
}

// Remember it, with Giphy's title for the list. The title lookup sends only the GIF id.
async function remember() {
  const entry = history.find((g) => g.id === gif) || { id: gif, count: 0 };
  if (!entry.title) {
    try {
      const res = await fetch(`https://giphy.com/services/oembed?url=https://giphy.com/gifs/${gif}`, { signal: AbortSignal.timeout(5000) });
      entry.title = (await res.json()).title?.replace(/ - Find & Share on GIPHY$/, '') || '';
    } catch {}
  }
  entry.count += 1;
  entry.lastUsed = new Date().toISOString();
  mkdirSync(dirname(HISTORY_FILE), { recursive: true });
  writeFileSync(HISTORY_FILE, JSON.stringify([entry, ...history.filter((g) => g.id !== gif)], null, 2));
  return entry;
}

let seconds;
try { seconds = await sendGif(); } catch (e) { die(e.message); }
const entry = await remember().catch(() => null);
say(`Showing GIF ${gif}${entry?.title ? ` (${entry.title})` : ''} in room ${channel} for ${seconds}s.`);

if (opt.hold) {
  say('Holding it up. Ctrl-C to stop; it clears when the last one expires.');
  process.on('SIGINT', () => process.exit(0));
  for (;;) {
    await sleep(Math.max(5, seconds - 2) * 1000); // a little early, so it does not blink off between sends
    try { seconds = await sendGif(); } catch (e) { say(`${e.message}; retrying in 10s.`); await sleep(10000); }
  }
}
