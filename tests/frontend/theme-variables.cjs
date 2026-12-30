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
   '--bg-disabled': '#444', '--border': '#333', '--border-subtle': '#444', '--border-control': '#555',
  '--text': '#fff', '--text-1': '#ddd', '--text-2': '#ccc', '--text-3': '#bbb', '--text-4': '#aaa', '--text-5': '#999',
  '--text-6': '#888', '--text-7': '#777', '--text-8': '#666',
  '--accent': '#4CAF50', '--accent-fill': '#2e7d32', '--accent-fill-hover': '#256b29', '--danger-fill': '#b3261e', '--danger-fill-hover': '#8c1d18', '--danger-text': '#ff8a80', '--danger': '#f44336',
  '--info': '#2196F3',
  '--warn': '#ff9800', '--warn-text': '#ffb300',
  '--neutral': '#666', '--neutral-hover': '#555', '--on-fill': '#fff', '--icon-color': '#fff',
  '--backdrop': 'rgba(0,0,0,0.65)', '--tint-hover': 'rgba(255, 255, 255, 0.05)', '--tint-hover-strong': 'rgba(255, 255, 255, 0.1)',
  '--shadow': 'rgba(0, 0, 0, 0.3)', '--shadow-modal': 'rgba(0,0,0,0.5)',
  '--accent-ring': 'rgba(76, 175, 80, 0.2)', '--accent-shadow': 'rgba(76, 175, 80, 0.3)', '--info-tint': 'rgba(33, 150, 243, 0.18)',
  '--tl-bg': '#1a1a1a', '--tl-tick-major': '#555', '--tl-tick-minor': '#333', '--tl-label': '#888', '--tl-playhead': '#fff',
  '--neon-1': '#22d3ee', '--neon-2': '#c06bff', '--neon-3': '#ff4fd8', '--neon-4': '#39ff9c',
  '--glow-ok': '#39e58c', '--glow-warn': '#ffb300', '--glow-error': '#ff4d4d', '--on-glow': '#111',
};
// Surfaces that stay dark in both themes (video tiles and the messages on them).
const KEEP = [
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
// Sizes that a script measures and sets, not colours.
const measured = new Set(sources.flatMap(file => [...read(file).matchAll(/setProperty\('(--[a-z0-9-]+)'/g)].map(m => m[1])));
// Set by a rule for its own element (which glow colour, how far it follows the pointer), always from the variables above.
const own = new Set(['--glow', '--follow']);
for (const file of sources) {
  for (const m of read(file).matchAll(/(--glow|--follow):\s*([^;}]+)/g)) assert.match(m[2], /^var\(--(glow|neon)-[a-z0-9]+\)$|^[\d.]+$/, `${file}: ${m[0]}`);
  for (const m of read(file).matchAll(/var\(\s*(--[a-z0-9-]+)/g)) {
    if (measured.has(m[1]) || own.has(m[1])) continue;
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
  if (r.sel === ':root' || r.sel === ':root[data-theme="light"]' || r.sel.startsWith('@media (prefers-color-scheme: light)')) continue;
  for (const hit of r.body.replace(/\/\*[\s\S]*?\*\//g, '').match(COLOUR) || []) left.push(`${r.sel} | ${hit}`);
}
assert.deepEqual(left.sort(), KEEP.slice().sort(), 'style.css keeps colour literals only on video surfaces');

// 4. The light set (CP4): two identical blocks, the same variables as the dark set, and every contrast pair reaches its ratio.
const EXPECTED_LIGHT = {"--bg-page": "#f3f4f6", "--bg-surface": "#ffffff", "--bg-panel": "#e8ebef", "--bg-control": "#ffffff", "--bg-hover": "#e3e6ea", "--bg-disabled": "#d5d9de", "--border": "#c9ced4", "--border-subtle": "#b8bec6", "--border-control": "#7a818a", "--text": "#14181c", "--text-1": "#2a2f35", "--text-2": "#30363d", "--text-3": "#3a4048", "--text-4": "#434a52", "--text-5": "#4a525a", "--text-6": "#545c65", "--text-7": "#5a626c", "--text-8": "#575f69", "--accent": "#256b29", "--accent-fill": "#256b29", "--accent-fill-hover": "#1b5e20", "--danger-fill": "#bd2222", "--danger-fill-hover": "#a51d1d", "--danger-text": "#bd2222", "--danger": "#bd2222", "--info": "#1565c0", "--warn": "#8f4e00", "--warn-text": "#8a5a00", "--neutral": "#596069", "--neutral-hover": "#434950", "--on-fill": "#ffffff", "--icon-color": "#14181c", "--backdrop": "rgba(0,0,0,0.5)", "--tint-hover": "rgba(0,0,0,0.05)", "--tint-hover-strong": "rgba(0,0,0,0.1)", "--shadow": "rgba(0,0,0,0.18)", "--shadow-modal": "rgba(0,0,0,0.25)", "--accent-ring": "rgba(37,107,41,0.25)", "--accent-shadow": "rgba(37,107,41,0.3)", "--info-tint": "rgba(21,101,192,0.15)", "--tl-bg": "#ffffff", "--tl-tick-major": "#7a818a", "--tl-tick-minor": "#d0d5db", "--tl-label": "#545c65", "--tl-playhead": "#14181c","--neon-1":"#0797b8","--neon-2":"#8b3dff","--neon-3":"#e0249f","--neon-4":"#0ea968","--glow-ok":"#14914f","--glow-warn":"#a85f00","--glow-error":"#d32f2f","--on-glow":"#ffffff"};
const blockBody = (re, label) => { const m = style.match(re); assert.ok(m, label + ' is present'); return m[1]; };
const mediaBody = blockBody(/@media \(prefers-color-scheme: light\)\s*\{\s*:root:not\(\[data-theme="dark"\]\)\s*\{([^}]*)\}\s*\}/, 'the light media block');
const attrBody = blockBody(/:root\[data-theme="light"\]\s*\{([^}]*)\}/, 'the light attribute block');
const squash = s => s.replace(/\s+/g, ' ').trim();
assert.equal(squash(attrBody), squash(mediaBody), 'the two light blocks are identical');
const parseSet = body => {
  const out = {};
  for (const m of body.matchAll(/(--[a-z0-9-]+)\s*:\s*([^;]+);/g)) { assert.ok(!(m[1] in out), `${m[1]} is defined twice in a light block`); out[m[1]] = m[2].trim(); }
  return out;
};
const lightSet = parseSet(mediaBody);
assert.deepEqual(Object.keys(lightSet), Object.keys(defined), 'the light set defines every dark variable, in the same order');
assert.deepEqual(lightSet, EXPECTED_LIGHT, 'the light set matches the spec');
assert.match(mediaBody, /color-scheme:\s*light;/, 'the light blocks declare color-scheme: light');
assert.match(rootMatch[1], /color-scheme:\s*dark;/, ':root declares color-scheme: dark');
const luminance = hex => {
  assert.match(hex, /^#[0-9a-f]{6}$/i, `${hex} is a six digit colour`);
  const v = parseInt(hex.slice(1), 16), channel = shift => { const c = ((v >> shift) & 255) / 255; return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4); };
  return 0.2126 * channel(16) + 0.7152 * channel(8) + 0.0722 * channel(0);
};
const long = hex => /^#[0-9a-f]{3}$/i.test(hex) ? '#' + [...hex.slice(1)].map(c => c + c).join('') : hex;
const ratio = (a, b, set = lightSet) => { const [x, y] = [luminance(long(set[a])), luminance(long(set[b]))].sort((p, q) => q - p); return (x + 0.05) / (y + 0.05); };
const TEXTS = ['--text', ...[1, 2, 3, 4, 5, 6, 7, 8].map(n => `--text-${n}`)];
const SURFACES = ['--bg-page', '--bg-surface', '--bg-panel', '--bg-control', '--bg-hover', '--tl-bg'];
const FILLS = ['--accent-fill', '--accent-fill-hover', '--danger-fill', '--danger-fill-hover', '--info', '--neutral', '--neutral-hover'];
const PAIRS = [
  ...TEXTS.flatMap(t => SURFACES.map(s => [t, s, 4.5])),
  ...FILLS.map(f => ['--on-fill', f, 4.5]),
  ...['--accent', '--danger', '--danger-text', '--warn'].flatMap(c => SURFACES.map(s => [c, s, 4.5])),
  ...['--bg-panel', '--bg-hover'].map(s => ['--warn-text', s, 4.5]),
  ...['--bg-surface', '--bg-panel', '--bg-hover', '--bg-control', '--bg-page'].map(s => ['--border-control', s, 3]),
  ...['--bg-panel', '--bg-hover', '--bg-surface'].map(s => ['--icon-color', s, 3]),
  ['--tl-tick-major', '--tl-bg', 3], ['--tl-playhead', '--tl-bg', 3], ['--accent', '--tl-bg', 3], ['--tl-label', '--tl-bg', 4.5],
  ['--accent', '--bg-hover', 3], ['--on-fill', '--accent', 3],
  ...['--glow-ok', '--glow-warn', '--glow-error'].flatMap(g => [[g, '--bg-surface', 3], ['--on-glow', g, g === '--glow-ok' ? 3 : 4.5]]), // green carries no number
];
for (const [fg, bg, need] of PAIRS) assert.ok(ratio(fg, bg) >= need, `${fg} on ${bg} is ${ratio(fg, bg).toFixed(2)}, needs ${need}`);

// The fills and the red text are new in both sets, so the dark ones are checked too.
for (const [fg, bg] of [...['--accent-fill', '--accent-fill-hover', '--danger-fill', '--danger-fill-hover'].map(f => ['--on-fill', f]), ...['--bg-page', '--bg-surface', '--bg-panel', '--bg-control'].map(b => ['--danger-text', b])])
  assert.ok(ratio(fg, bg, defined) >= 4.5, `dark: ${fg} on ${bg} is ${ratio(fg, bg, defined).toFixed(2)}, needs 4.5`);

console.log(`PASS theme-variables: ${Object.keys(defined).length} dark variables defined, ${used.size} in use, only the video surfaces keep literal colours; the light set matches, the two light blocks are identical, ${PAIRS.length} contrast pairs reach their ratio`);
