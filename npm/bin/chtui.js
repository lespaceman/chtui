#!/usr/bin/env node
// Runs the chtui binary shipped in this package (a universal macOS build).
const { spawnSync } = require('node:child_process');
const { join } = require('node:path');

if (process.platform !== 'darwin') {
  console.error('chtui runs on macOS only: it uses the audio SDK inside Clubdeck.app.');
  process.exit(1);
}
const r = spawnSync(join(__dirname, 'chtui'), process.argv.slice(2), { stdio: 'inherit' });
if (r.error) {
  console.error('chtui: could not start the bundled binary: ' + r.error.message);
  process.exit(1);
}
if (r.signal) process.kill(process.pid, r.signal);
process.exit(r.status ?? 1);
