// Resolves the obfuscator's string-table lookups in main.prod.js so the code is readable.
// Only the string-array literal is evaluated (in an empty VM context); no app code runs.
import fs from 'node:fs'; import vm from 'node:vm';
const s = fs.readFileSync('src/main.prod.js', 'utf8');
let i = s.indexOf('[') + 1, q = null;
for (; i < s.length; i++) { const c = s[i]; if (q) { if (c === '\\') i++; else if (c === q) q = null; } else if (c === "'" || c === '"') q = c; else if (c === ']') break; }
const arr = vm.runInNewContext(s.slice(s.indexOf('['), i + 1), Object.create(null), { timeout: 5000 });
const rest = s.slice(i + 1);
const offset = Number(rest.match(/=_0x[0-9a-f]+-(0x[0-9a-f]+);/)[1]);
const rot = rest.match(/try\{var _0x[0-9a-f]+=(.+?);if\(_0x[0-9a-f]+===_0x[0-9a-f]+\)break/)[1];
const target = Number(rest.match(/\}\(a0_0x[0-9a-f]+,(0x[0-9a-f]+)\)/)[1]);
const get = (n) => arr[n - offset];
const expr = rot.replace(/parseInt\(_0x[0-9a-f]+\((0x[0-9a-f]+)\)\)/g, (_, h) => `P(${Number(h)})`);
if (!/^[-+*\/P()0-9\s]+$/.test(expr)) throw new Error('unexpected rotation expression: ' + expr);
const calc = new Function('P', 'return ' + expr);
let n = 0;
for (; n <= arr.length; n++) { let v; try { v = calc((k) => parseInt(get(k))); } catch { v = NaN; } if (v === target) break; arr.push(arr.shift()); }
if (n > arr.length) throw new Error('rotation not found');
const root = rest.match(/^;?function (a0_0x[0-9a-f]+)\(/)[1];
const aliases = new Set([root]);
for (let grew = true; grew;) { grew = false; for (const m of rest.matchAll(/(_0x[0-9a-f]+)=(a0_0x[0-9a-f]+|_0x[0-9a-f]+)(?=[,;)])/g)) if (aliases.has(m[2]) && !aliases.has(m[1])) { aliases.add(m[1]); grew = true; } }
let count = 0;
const out = rest.replace(/(a0_0x[0-9a-f]+|_0x[0-9a-f]+)\((0x[0-9a-f]+)\)/g, (m, name, h) => { if (!aliases.has(name)) return m; const v = get(Number(h)); if (typeof v !== 'string') return m; count++; return JSON.stringify(v); });
fs.writeFileSync('src/main.deob.js', out);
console.error(`strings=${arr.length} rotation=${n} aliases=${aliases.size} replaced=${count}`);
