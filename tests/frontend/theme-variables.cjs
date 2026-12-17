'use strict';
// CP0 of #60: the dark colour set is defined once at the top of style.css, every variable in use is defined,
// and the only colour literals left in style.css are the video surfaces that stay dark in both themes.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.join(__dirname, '..', '..');
const read = file => fs.readFileSync(path.join(root, file), 'utf8');
const list = (dir, ext) => fs.existsSync(path.join(root, dir)) ? fs.readdirSync(path.join(root, dir)).filter(n => n.endsWith(ext)).map(n => dir + '/' + n) : [];

const EXPECTED_DARK = {
  '--bg-page': '#1a1a1a', '--bg-surface': '#2a2a2a', '--bg-panel': '#1f1f1f', '--bg-control': '#333', '--bg-hover': '#333',
  '--bg-box': '#3a3a3a', '--bg-disabled': '#444', '--border': '#333', '--border-subtle': '#444', '--border-control': '#555',
  '--text': '#fff', '--text-1': '#ddd', '--text-2': '#ccc', '--text-3': '#bbb', '--text-4': '#aaa', '--text-5': '#999',
  '--text-6': '#888', '--text-7': '#777', '--text-8': '#666',
  '--accent': '#4CAF50', '--accent-hover': '#45a049', '--danger': '#f44336', '--danger-hover': '#da190b',
  '--info': '#2196F3', '--info-hover': '#0b7dda', '--orange': '#ff6b00', '--orange-hover': '#e65100',
  '--warn': '#ff9800', '--warn-hover': '#f57c00', '--warn-text': '#ffb300', '--purple': '#9C27B0', '--purple-hover': '#7B1FA2',
  '--neutral': '#666', '--neutral-hover': '#555', '--on-fill': '#fff', '--icon-color': '#fff',
  '--backdrop': 'rgba(0,0,0,0.9)', '--tint-hover': 'rgba(255, 255, 255, 0.05)', '--tint-hover-strong': 'rgba(255, 255, 255, 0.1)',
  '--shadow': 'rgba(0, 0, 0, 0.3)', '--shadow-modal': 'rgba(0,0,0,0.5)',
  '--accent-ring': 'rgba(76, 175, 80, 0.2)', '--accent-shadow': 'rgba(76, 175, 80, 0.3)', '--info-tint': 'rgba(33, 150, 243, 0.18)',
  '--tl-bg': '#1a1a1a', '--tl-tick-major': '#555', '--tl-tick-minor': '#333', '--tl-label': '#888', '--tl-playhead': '#fff',
};
// Surfaces that stay dark in both themes (video tiles and the messages on them).
const KEEP = [
  '.stream-container | #000', '.stream-error | #f44336', '.stream-loading | #4CAF50',
  '.playback-video-container | #000', '.placeholder-text | #666',
  '.video-grid | #000', '.video-cell | #1a1a1a', '.video-cell video | #000',
  '.video-label | rgba(0, 0, 0, 0.8)', '.video-label | #fff', '.video-label | #4CAF50',
];

const style = read('web/static/style.css');
const iconsCss = read('web/static/icons.css');

// 1. The dark set is the first rule and holds exactly the expected values.
const rootMatch = style.match(/:root\s*\{([^}]*)\}/);
assert.ok(rootMatch, 'style.css defines :root');
const defined = {};
for (const m of rootMatch[1].matchAll(/(--[a-z0-9-]+)\s*:\s*([^;]+);/g)) {
  assert.ok(!(m[1] in defined), `${m[1]} is defined twice`);
  defined[m[1]] = m[2].trim();
}
assert.deepEqual(defined, EXPECTED_DARK, 'the dark set matches the colours the interface used before the theme work');

// 2. Every variable that is used is defined, and --icon-color has one owner.
const sources = [...list('web/static', '.css'), ...list('web/templates', '.html'), ...list('web/static/js', '.js')];
const used = new Set();
for (const file of sources) {
  for (const m of read(file).matchAll(/var\(\s*(--[a-z0-9-]+)/g)) {
    used.add(m[1]);
    assert.ok(m[1] in defined, `${file} uses ${m[1]}, which is not defined`);
  }
}
assert.doesNotMatch(iconsCss, /--icon-color\s*:/, 'icons.css must not define --icon-color');
assert.ok(used.has('--icon-color'), '--icon-color is still used');

// 3. Colour literals left in style.css are only the KEEP list.
function rules(text) {
  const out = []; let depth = 0, selStart = 0, open = 0, sel = '', i = 0;
  while (i < text.length) {
    if (text.startsWith('/*', i)) { const e = text.indexOf('*/', i + 2); assert.ok(e > 0, 'unterminated comment'); i = e + 2; if (depth === 0) selStart = i; continue; }
    const c = text[i];
    if (c === '{') { if (depth === 0) { open = i; sel = text.slice(selStart, i).replace(/\s+/g, ' ').replace(/\s*,\s*/g, ', ').trim(); } depth++; }
    else if (c === '}') { depth--; if (depth === 0) { out.push({ sel, body: text.slice(open + 1, i) }); selStart = i + 1; } }
    i++;
  }
  assert.equal(depth, 0, 'balanced braces');
  return out;
}
const COLOUR = /#[0-9A-Fa-f]{3,8}(?![0-9A-Za-z_-])|rgba?\([^)]*\)|(?<![0-9A-Za-z_-])white(?![0-9A-Za-z_-])/g;
const left = [];
for (const r of rules(style)) {
  if (r.sel === ':root') continue;
  for (const hit of r.body.replace(/\/\*[\s\S]*?\*\//g, '').match(COLOUR) || []) left.push(`${r.sel} | ${hit}`);
}
assert.deepEqual(left.sort(), KEEP.slice().sort(), 'style.css keeps colour literals only on video surfaces');

console.log(`PASS theme-variables: ${Object.keys(defined).length} dark variables defined, ${used.size} in use, only the video surfaces keep literal colours`);
