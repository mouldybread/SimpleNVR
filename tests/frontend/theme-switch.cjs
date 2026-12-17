'use strict';
// CP5 of #60: the System, Light, Dark switch. theme.js applies the saved choice, the header button cycles it,
// and the page is wired so the choice is applied before the stylesheets.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..', '..');
const read = file => fs.readFileSync(path.join(root, file), 'utf8');
const source = read('web/static/js/theme.js'), html = read('web/templates/index.html'), iconsCss = read('web/static/icons.css');
const LABEL = {
  system: 'Theme: System. Switch to Light.', light: 'Theme: Light. Switch to Dark.', dark: 'Theme: Dark. Switch to System.',
};

function harness({ stored = null, blocked = false, readyState = 'complete' } = {}) {
  const attrs = {}, store = {}, listeners = {}, events = [];
  const button = { attrs: {}, setAttribute(k, v) { this.attrs[k] = v; } };
  if (stored !== null) store['simplenvr-theme'] = stored;
  const documentElement = {
    setAttribute(k, v) { attrs[k] = String(v); }, removeAttribute(k) { delete attrs[k]; }, getAttribute(k) { return k in attrs ? attrs[k] : null; },
  };
  const localStorage = blocked
    ? { getItem() { throw new Error('blocked'); }, setItem() { throw new Error('blocked'); } }
    : { getItem: k => (k in store ? store[k] : null), setItem(k, v) { store[k] = String(v); } };
  const document = {
    readyState, documentElement, getElementById: id => (id === 'theme-btn' ? button : null),
    addEventListener(type, fn) { listeners[type] = fn; }, dispatchEvent(e) { events.push(e); return true; },
  };
  class CustomEvent { constructor(type, init) { this.type = type; this.detail = init && init.detail; } }
  const context = vm.createContext({ document, localStorage, CustomEvent, console });
  vm.runInContext(source, context, { filename: 'theme.js' });
  return { attrs, store, listeners, events, button, run: code => vm.runInContext(code, context) };
}

// 1. The saved choice is applied when the script loads.
{
  const h = harness();
  assert.ok(!('data-theme' in h.attrs), 'no saved choice means System: no data-theme');
  assert.equal(h.button.attrs['aria-label'], LABEL.system);
  assert.equal(h.button.attrs.title, LABEL.system);
}
for (const mode of ['light', 'dark']) {
  const h = harness({ stored: mode });
  assert.equal(h.attrs['data-theme'], mode, `a saved ${mode} choice is applied`);
  assert.equal(h.button.attrs['aria-label'], LABEL[mode]);
}
{
  const h = harness({ stored: 'blue' });
  assert.ok(!('data-theme' in h.attrs), 'an unknown saved value falls back to System');
}
{
  const h = harness({ stored: 'system' });
  assert.ok(!('data-theme' in h.attrs));
}

// 2. The button cycles System, Light, Dark, System, saves each choice and announces it.
{
  const h = harness();
  const steps = [['light', 'light'], ['dark', 'dark'], ['system', null]];
  steps.forEach(([mode, attr], i) => {
    h.run('cycleTheme()');
    assert.equal(h.attrs['data-theme'] ?? null, attr, `step ${i + 1}: data-theme`);
    assert.equal(h.store['simplenvr-theme'], mode, `step ${i + 1}: saved choice`);
    assert.equal(h.button.attrs['aria-label'], LABEL[mode], `step ${i + 1}: aria-label`);
    assert.equal(h.button.attrs.title, LABEL[mode], `step ${i + 1}: title`);
    assert.equal(h.events.length, i + 1, `step ${i + 1}: one themechange event per click`);
    assert.equal(h.events[i].type, 'themechange');
    assert.equal(h.events[i].detail.mode, mode);
  });
  assert.ok(!('data-theme' in h.attrs), 'System removes data-theme again');
}

// 3. Blocked storage (private modes) never breaks the page or the switch.
{
  const h = harness({ blocked: true });
  assert.ok(!('data-theme' in h.attrs));
  h.run('cycleTheme()');
  assert.equal(h.attrs['data-theme'], 'light', 'the switch still works for this page');
  assert.equal(h.events.length, 1);
}

// 4. While the document is still loading, the button label waits for DOMContentLoaded.
{
  const h = harness({ stored: 'dark', readyState: 'loading' });
  assert.equal(h.attrs['data-theme'], 'dark', 'data-theme is set at once, before the first paint');
  assert.deepEqual(h.button.attrs, {}, 'the button is not touched before it exists');
  assert.equal(typeof h.listeners.DOMContentLoaded, 'function');
  h.listeners.DOMContentLoaded();
  assert.equal(h.button.attrs['aria-label'], LABEL.dark);
}

// 5. Wiring in the page.
{
  const head = html.slice(html.indexOf('<head>'), html.indexOf('</head>'));
  const tag = '<script src="/static/js/theme.js"></script>';
  assert.equal(html.split(tag).length - 1, 1, 'index.html loads theme.js once');
  assert.ok(head.includes(tag), 'theme.js loads in <head>');
  assert.ok(head.indexOf(tag) < head.indexOf('<link rel="stylesheet"'), 'theme.js comes before the stylesheets');
  const box = html.match(/<div class="header-icon-box"[^>]*>([\s\S]*?)<\/div>/);
  assert.ok(box, 'the header icon box exists');
  const button = box[1].match(/<button id="theme-btn"[^>]*>([\s\S]*?)<\/button>/);
  assert.ok(button, 'the theme button is in the header icon box');
  const open = button[0].slice(0, button[0].indexOf('>') + 1);
  assert.match(open, /\stype="button"/);
  assert.match(open, /\sonclick="cycleTheme\(\)"/);
  assert.ok(open.includes(`aria-label="${LABEL.system}"`) && open.includes(`title="${LABEL.system}"`), 'the markup starts as System');
  assert.doesNotMatch(open, /color\s*:/, 'the button sets no colour of its own');
  assert.deepEqual([...button[1].matchAll(/class="icon icon-lg (icon-theme-[a-z]+)"[^>]*><use href="\/static\/icons\.svg#i-([a-z]+)"/g)].map(m => [m[1], m[2]]),
    [['icon-theme-system', 'monitor'], ['icon-theme-light', 'sun'], ['icon-theme-dark', 'moon']], 'one icon per choice, from the sprite');
  const flat = iconsCss.replace(/\s+/g, ' ');
  for (const rule of [
    '.icon-theme-light, .icon-theme-dark { display: none; }',
    ':root[data-theme="light"] .icon-theme-system, :root[data-theme="dark"] .icon-theme-system { display: none; }',
    ':root[data-theme="light"] .icon-theme-light, :root[data-theme="dark"] .icon-theme-dark { display: inline; }',
  ]) assert.ok(flat.includes(rule), `icons.css has the rule ${rule}`);
}

// 6. The canvas listens for the event the switch fires, and the script builds nothing from strings.
assert.ok(read('web/static/js/playback-canvas.js').includes("addEventListener('themechange'"), 'the timeline canvas listens for themechange');
assert.ok(source.includes("'themechange'"), 'theme.js fires themechange');
assert.doesNotMatch(source, /innerHTML|outerHTML|insertAdjacentHTML|document\.write|eval\(/, 'theme.js builds no HTML');

console.log('PASS theme-switch: saved choice applied before first paint, button cycles System, Light, Dark with saved choice and themechange, blocked storage is safe, page wiring and icon rules present');
