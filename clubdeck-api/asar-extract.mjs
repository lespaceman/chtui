// Minimal asar reader: lists files, extracts those matching a regex.
import fs from 'node:fs'; import path from 'node:path';
const [,, asar, outDir, pattern] = process.argv;
const fd = fs.openSync(asar, 'r');
const head = Buffer.alloc(16); fs.readSync(fd, head, 0, 16, 0);
const headerSize = head.readUInt32LE(4), jsonLen = head.readUInt32LE(12);
const json = Buffer.alloc(jsonLen); fs.readSync(fd, json, 0, jsonLen, 16);
const base = 8 + headerSize; const re = pattern ? new RegExp(pattern) : null;
const walk = (node, p) => { for (const [name, n] of Object.entries(node.files || {})) { const fp = p ? p + '/' + name : name;
  if (n.files) walk(n, fp); else if (!fp.startsWith('node_modules/')) { console.log(String(n.size).padStart(10), fp, n.unpacked ? '(unpacked)' : '');
    if (re && re.test(fp) && !n.unpacked) { const b = Buffer.alloc(n.size); fs.readSync(fd, b, 0, n.size, base + Number(n.offset)); const o = path.join(outDir, fp); fs.mkdirSync(path.dirname(o), { recursive: true }); fs.writeFileSync(o, b); } } } };
walk(JSON.parse(json.toString()), '');
