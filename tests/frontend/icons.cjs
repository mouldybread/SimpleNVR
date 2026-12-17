'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..', '..');
const read = file => fs.readFileSync(path.join(root, file), 'utf8');

const MAPPED = ['circle-dot','play','pause','volume-x','volume-2','maximize','minimize','clipboard-list','upload','video','lock','radio','house','x','camera','chevron-down','link','plus','check','triangle-alert','grip-vertical','trash-2','refresh-cw','skip-back','skip-forward','chevron-left','chevron-right','clock','timer','monitor-play','bell','eye','user','car','package','backpack','arrow-right','siren','info','circle-x','sun','moon','monitor'];

const spriteSource = read('web/static/icons.svg');
const scriptSource = read('web/static/js/icons.js');
const cssSource = read('web/static/icons.css');
const styleSource = read('web/static/style.css');
const licence = read('web/static/icons/LICENSE-lucide.txt');
const indexHtml = read('web/templates/index.html');

// Sprite: every symbol holds path elements only, with one unique id each.
const sprite = new Map();
const symbols = [...spriteSource.matchAll(/<symbol id="i-([a-z0-9-]+)" viewBox="0 0 24 24">(.*?)<\/symbol>/g)];
for (const match of symbols) {
  const body = match[2];
  assert.equal(body.replace(/<path d="[^"<>]*"\/>/g, ''), '', `symbol ${match[1]} holds something other than path elements`);
  sprite.set(match[1], [...body.matchAll(/<path d="([^"]*)"\/>/g)].map(m => m[1]));
}
assert.equal((spriteSource.match(/<symbol\b/g) || []).length, symbols.length, 'every symbol is well formed');
assert.equal(symbols.length, sprite.size, 'symbol ids are unique');
assert.doesNotMatch(spriteSource, /<(circle|line|rect|polyline|polygon|ellipse)\b/, 'shapes are converted to path data');

// icons.js: load it with a fake document that rejects innerHTML.
function fakeElement(ns, tag) {
  const element = { ns, tag, attrs: {}, children: [], setAttribute(name, value) { this.attrs[name] = String(value); }, appendChild(child) { this.children.push(child); return child; } };
  Object.defineProperty(element, 'innerHTML', { set() { throw new Error('innerHTML must not be used'); } });
  return element;
}
const api = vm.runInNewContext(scriptSource + '\n;({ ICON_PATHS, iconElement, iconSvgMarkup, iconKnown });', { document: { createElementNS: fakeElement } });
assert.doesNotMatch(scriptSource, /innerHTML|outerHTML|insertAdjacentHTML|document\.write/, 'icons.js builds nodes with DOM methods only');

// Parity between ICON_PATHS and the sprite.
const jsPaths = JSON.parse(JSON.stringify(api.ICON_PATHS));
assert.deepEqual(Object.keys(jsPaths).sort(), [...sprite.keys()].sort(), 'ICON_PATHS and the sprite list the same icons');
for (const [name, paths] of Object.entries(jsPaths)) {
  assert.deepEqual(sprite.get(name), paths, `path data differs for ${name}`);
  assert.ok(paths.length > 0, `${name} has path data`);
  for (const d of paths) assert.match(d, /^[MmLlHhVvCcSsQqTtAaZz0-9eE.,\s+-]+$/, `${name} path data holds only path commands and numbers`);
}
for (const name of MAPPED) assert.ok(sprite.has(name) && name in jsPaths, `mapped icon ${name} exists in the sprite and in ICON_PATHS`);

// Helpers.
const bell = api.iconElement('bell', 'icon-lg');
assert.equal(bell.tag, 'svg');
assert.equal(bell.attrs.class, 'icon icon-lg');
assert.equal(bell.attrs['aria-hidden'], 'true');
assert.equal(bell.attrs.focusable, 'false');
assert.equal(bell.children.length, 1);
assert.equal(bell.children[0].tag, 'use');
assert.equal(bell.children[0].attrs.href, '/static/icons.svg#i-bell');
assert.equal(api.iconElement('play').attrs.class, 'icon');
for (const bad of ['nope', '__proto__', 'constructor', '', undefined, null, 42]) assert.throws(() => api.iconElement(bad), /Unknown icon/);
assert.equal(api.iconSvgMarkup('bell', 'icon-lg'), '<svg class="icon icon-lg" aria-hidden="true" focusable="false"><use href="/static/icons.svg#i-bell"/></svg>');
assert.throws(() => api.iconSvgMarkup('bell', 'x" onload="y'), /Unknown icon/);
assert.throws(() => api.iconSvgMarkup('<script>'), /Unknown icon/);

// Licence, CSS and page wiring.
assert.match(licence, /ISC License/);
assert.match(licence, /The MIT License/);
assert.match(licence, /Cole Bemis/);
assert.match(licence, /Lucide Icons and Contributors/);
assert.match(styleSource, /--icon-color:\s*#fff/);
assert.doesNotMatch(cssSource, /--icon-color\s*:/, 'icons.css uses --icon-color but the theme sets define it');
assert.match(cssSource, /stroke:\s*currentColor/);
assert.match(cssSource, /stroke-linecap:\s*round/);
assert.match(cssSource, /color:\s*var\(--icon-color\)/);
const linkAt = indexHtml.indexOf('<link rel="stylesheet" href="/static/icons.css">');
const iconsAt = indexHtml.indexOf('<script src="/static/js/icons.js"></script>');
const coreAt = indexHtml.indexOf('<script src="/static/js/core.js"></script>');
assert.ok(linkAt > -1, 'index.html links icons.css');
assert.ok(iconsAt > -1 && coreAt > -1 && iconsAt < coreAt, 'index.html loads icons.js before every other script');

console.log(`PASS icons: ${sprite.size} icons, sprite and ICON_PATHS match, helpers build nodes without innerHTML, licence and wiring present`);
