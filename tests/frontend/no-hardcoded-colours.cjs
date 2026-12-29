'use strict';
// CP6 of #60: no new colour literal in web/ or login_page.go unless it is on the allowlist below.
// Colours belong in the variables at the top of style.css. Each allowlist entry names the file, the literal,
// how many times it may appear and why it stays a literal. A stale entry (the literal is gone or appears less
// often) also fails, so the list stays exact.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.join(__dirname, '..', '..');
const read = file => fs.readFileSync(path.join(root, file), 'utf8');

// Same detector as the scan used for the inventory. HTML entities (&#9660;) and ids (#delete-code) are not colours.
const COLOUR = /(?<![&0-9A-Za-z_-])#[0-9A-Fa-f]{3,8}(?![0-9A-Za-z_-])|\brgba?\([^)]*\)|\bhsla?\([^)]*\)|(?<![0-9A-Za-z_.#\/-])(?:white|black)(?![0-9A-Za-z_-])/g;
const normalise = hit => hit.toLowerCase().replace(/\s+/g, '');
function literals(text) {
  const counts = {};
  for (const m of text.matchAll(COLOUR)) { const k = normalise(m[0]); counts[k] = (counts[k] || 0) + 1; }
  return counts;
}

const PALETTE = ['#3b82f6', '#10b981', '#f59e0b', '#ef4444', '#8b5cf6', '#ec4899', '#06b6d4', '#84cc16',
  '#f97316', '#14b8a6', '#a855f7', '#f43f5e', '#0ea5e9', '#eab308', '#6366f1', '#d946ef'];
const ALLOW = {
  'web/static/style.css': [
    // The dark set and the two light sets are removed before scanning; what is left are the video surfaces.
    ['#000', 2, 'video surfaces: .video-grid, .video-cell video'],
    ['#1a1a1a', 1, 'video surface: .video-cell'],
    ['#4caf50', 1, 'on the video surface: the .video-label border'],
    ['#fff', 1, 'video overlay text: .video-label'],
    ['rgba(0,0,0,0.8)', 1, 'video overlay background: .video-label'],
  ],
  'web/static/js/playback-state.js': PALETTE.map(c => [c, 1, 'camera colour palette: labels and timeline blocks, the same in both themes']),
  'web/static/js/playback-camera-date.js': [
    ['#fff', 1, 'white text on a camera palette colour in the camera dropdown'],
  ],
  'web/static/js/playback-video-controls.js': [
    ['#888', 3, 'messages inside the dark video grid ("Select cameras", "No Recording", label fallback)'],
    ['#1a1a1a', 1, 'video cell background, a video surface'],
  ],
  'web/static/js/playback-canvas.js': [
    // Line 43: TIMELINE_THEME_FALLBACK, the dark values used when the page has no computed style.
    // tests/frontend/timeline-canvas.cjs checks that each one equals the dark value in style.css.
    ['#1a1a1a', 1, 'dark fallback of --tl-bg'],
    ['#555', 1, 'dark fallback of --tl-tick-major'],
    ['#333', 1, 'dark fallback of --tl-tick-minor'],
    ['rgba(76,175,80,0.3)', 1, 'dark fallback of --accent-shadow'],
    ['#f44336', 1, 'dark fallback of --danger'],
    ['#ffb300', 1, 'dark fallback of --warn-text, the amber of the part of an open block that cannot be played yet'],
    ['#fff', 4, 'dark fallbacks of --tl-playhead and --on-fill, the white icon stroke on the marker disc, and the tooltip text'],
    ['#888', 4, 'dark fallback of --tl-label, the segment colour when a camera has no palette entry, and two tooltip hint lines'],
    ['#4caf50', 3, 'dark fallback of --accent and two tooltip headings'],
    ['#ccc', 2, 'tooltip detail lines: the tooltip stays dark in both themes'],
    ['rgba(0,0,0,0.9)', 1, 'tooltip background: the tooltip stays dark in both themes'],
    ['rgba(0,0,0,0.3)', 1, 'tooltip shadow: the tooltip stays dark in both themes'],
  ],
};
// cmd/simplenvr/login_page.go keeps its colours inside themedLoginCSS and loginLogoCSS: the login page is served before sign-in
// under a CSP that loads no files, so it cannot use style.css. Colours outside those constants are not allowed.
const LOGIN = 'cmd/simplenvr/login_page.go';

function removeBlock(text, start, label) {
  const at = text.search(start);
  assert.ok(at >= 0, `${label} is present`);
  const open = text.indexOf('{', at);
  let depth = 0, i = open;
  for (; i < text.length; i++) { if (text[i] === '{') depth++; else if (text[i] === '}' && --depth === 0) break; }
  assert.equal(depth, 0, `${label} has balanced braces`);
  return text.slice(0, at) + text.slice(i + 1);
}
function prepare(rel, text) {
  if (rel.endsWith('.css')) text = text.replace(/\/\*[\s\S]*?\*\//g, '');
  if (rel.endsWith('.js')) text = text.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^[ \t]*\/\/.*$/gm, '');
  if (rel === 'web/static/style.css') {
    text = removeBlock(text, /(^|\n):root\s*\{/, 'the dark set');
    text = removeBlock(text, /@media \(prefers-color-scheme: light\)\s*\{/, 'the light set in the media query');
    text = removeBlock(text, /:root\[data-theme="light"\]\s*\{/, 'the light set for data-theme');
  }
  if (rel === LOGIN) {
    for (const name of ['themedLoginCSS', 'loginLogoCSS']) {
      const start = text.indexOf(`const ${name} = \``);
      assert.ok(start >= 0, `login_page.go defines ${name}`);
      const end = text.indexOf('`', start + `const ${name} = \``.length);
      assert.ok(end > start, `${name} ends`);
      text = text.slice(0, start) + text.slice(end + 1);
    }
  }
  return text;
}

// The detector itself.
assert.deepEqual(literals('color: #FFF; background: rgba( 0, 0, 0, 0.5 ); x: white; y: var(--text);'), { '#fff': 1, 'rgba(0,0,0,0.5)': 1, white: 1 });
assert.deepEqual(literals('&#9660; getElementById("#delete-code") #add-camera-form white-space: nowrap; a#b'), {}, 'entities, ids and CSS words are not colours');
assert.deepEqual(literals('color:#4CAF50;border:1px solid #444'), { '#4caf50': 1, '#444': 1 });
assert.equal(prepare('web/static/js/x.js', '// white #fff\nconst a = 1; // keep\n/* #000 */ x').includes('#fff'), false, 'full-line comments are not scanned');

// The logo has the same colours on the sign-in page as in the header.
const style = read('web/static/style.css'), signIn = read(LOGIN);
for (const [, name, value] of signIn.slice(signIn.indexOf('const loginLogoCSS')).matchAll(/(--neon-\d): (#[0-9a-f]+);/g)) {
  assert.ok(style.includes(`${name}: ${value};`), `${name} ${value} on the sign-in page is also in style.css`);
}

// Collect the files.
const files = [];
(function walk(dir) {
  for (const entry of fs.readdirSync(path.join(root, dir), { withFileTypes: true })) {
    const rel = dir + '/' + entry.name;
    if (entry.isDirectory()) { if (entry.name !== 'icons') walk(rel); continue; }
    if (/\.(css|js|html)$/.test(entry.name)) files.push(rel);
  }
})('web');
files.push(LOGIN);
for (const rel of Object.keys(ALLOW)) assert.ok(files.includes(rel), `${rel} is on the allowlist but does not exist`);

const problems = [];
for (const rel of files.sort()) {
  const found = literals(prepare(rel, read(rel)));
  const allowed = {};
  for (const [literal, count] of ALLOW[rel] || []) allowed[literal] = (allowed[literal] || 0) + count;
  for (const literal of new Set([...Object.keys(found), ...Object.keys(allowed)])) {
    const have = found[literal] || 0, may = allowed[literal] || 0;
    if (have > may) problems.push(`${rel}: ${literal} appears ${have} time(s), the allowlist allows ${may}. Use a variable from style.css, or add an allowlist entry with a reason.`);
    if (have < may) problems.push(`${rel}: the allowlist allows ${may} of ${literal} but only ${have} remain. Remove or lower the entry.`);
  }
}
assert.deepEqual(problems, [], '\n' + problems.join('\n'));

const allowedTotal = Object.values(ALLOW).reduce((n, list) => n + list.reduce((m, e) => m + e[1], 0), 0);
console.log(`PASS no-hardcoded-colours: ${files.length} files scanned, ${allowedTotal} literals allowed with a reason, none unexpected; the theme sets in style.css and the login CSS constants are exempt`);
