'use strict';
// Every dialog shares one frame: a close button, then the title, then a scrolling body. Help is hidden behind a
// small button, can be turned off, and Escape closes what is on top.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..', '..');
const read = (...parts) => fs.readFileSync(path.join(root, ...parts), 'utf8');
const js = name => read('web', 'static', 'js', name);
const indexHtml = read('web', 'templates', 'index.html');
const css = read('web', 'static', 'dialogs.css');
const CLOSE_THEN_TITLE = /<button type="button" class="close" aria-label="Close"[^>]*>&times;<\/button>\s*<h2/g;

function filesAreLinkedOnceInOrder() {
  const links = Array.from(indexHtml.matchAll(/<link rel="stylesheet" href="([^"]+)">/g)).map(match => match[1]);
  assert.equal(links.filter(href => href === '/static/dialogs.css').length, 1);
  assert.ok(links.indexOf('/static/dialogs.css') > links.indexOf('/static/style.css'), 'it must come after style.css to win');
  const scripts = Array.from(indexHtml.matchAll(/<script src="([^"]+)"><\/script>/g)).map(match => match[1]);
  const at = scripts.indexOf('/static/js/dialogs.js');
  for (const user of ['modals', 'filesystem-ceiling', 'export-ui', 'session-settings', 'mqtt-settings', 'esphome-settings']) assert.ok(at >= 0 && at < scripts.indexOf('/static/js/' + user + '.js'), 'dialogs.js loads before ' + user);
}

function everyDialogHasTheSameFrame() {
  const count = source => (source.match(CLOSE_THEN_TITLE) || []).length;
  assert.equal(count(indexHtml), 3, 'the three confirmation dialogs');
  assert.equal(count(js('modals.js')), 3, 'live feed, recording mode and cameras');
  assert.equal(count(js('events.js')), 1, 'event log');
  for (const name of ['session-settings.js', 'mqtt-settings.js', 'esphome-settings.js']) assert.match(js(name), /buildDialog\(/, name + ' uses the shared frame');
  for (const name of ['modals.js', 'events.js', 'session-settings.js', 'mqtt-settings.js', 'esphome-settings.js', 'filesystem-ceiling.js']) {
    assert.doesNotMatch(js(name), /class="modal-content[^"]*"[^>]*style=|content\.style\.cssText/, name + ' does not style its own frame');
  }
  assert.match(css, /\.modal-content > \.close \{[^}]*position: absolute;/);
  assert.match(css, /\.dialog-body \{[^}]*overflow-y: auto;/, 'only the body scrolls, so the title and the buttons stay visible');
}

function eventLogKeepsItsControls() {
  const events = js('events.js');
  const at = id => { const index = events.indexOf('id="' + id + '"'); assert.ok(index > 0, id); return index; };
  assert.ok(at('events-filter-camera') < at('clear-filters-btn') && at('clear-filters-btn') < at('events-list') && at('events-list') < at('clear-all-events-btn'), 'filters, list, then clearing in the footer');
  assert.match(events, /<button id="clear-filters-btn"[^>]*>Reset Filters<\/button>/);
  assert.match(events, /<button id="clear-all-events-btn"[^>]*btn-danger[^>]*>Clear All Events<\/button>/);
  assert.match(events, /getElementById\('clear-all-events-btn'\)\.onclick = \(\) => openClearEventsModal\(\)/, 'it opens the confirmation dialog');
  assert.match(events, /getElementById\('clear-filters-btn'\)\.onclick = clearFilters/, 'Reset Filters only resets filters');
}

function settingsShowTheVersion() {
  const nodes = {'settings-version': {textContent: ''}, 'session-idle-minutes': {}, 'session-lifetime-minutes': {}, 'session-settings-status': {}};
  const context = vm.createContext({document: {getElementById: id => nodes[id] || null}});
  vm.runInContext(js('session-settings.js'), context);
  const data = {idle_minutes: 20, lifetime_minutes: 480, active_idle_minutes: 20, active_lifetime_minutes: 480};
  for (const [version, text] of [['v1.2.3', 'SimpleNVR v1.2.3'], ['dev', 'SimpleNVR development build']]) {
    context.applySessionSettings({...data, version});
    assert.equal(nodes['settings-version'].textContent, text);
  }
  assert.match(js('session-settings.js'), /footer\(about, uiButton\('session-settings-save'/, 'left of Save and restart');
  assert.match(js('session-settings.js'), /about\.href = PROJECT_URL;[^\n]*noopener/);
  // The release build passes its tag to the program.
  assert.match(read('Dockerfile'), /ARG VERSION=dev\nRUN .*-X main\.version=\$\{VERSION\}/);
  assert.match(read('.github/workflows/docker-publish.yml'), /build-args: \|\n\s+VERSION=\$\{\{ github\.ref_name \}\}/);
}

function titlesAreOnlyOnIconButtons() {
  for (const match of indexHtml.matchAll(/<(\w+)[^>]*\stitle="([^"]*)"[^>]*>(.*?)<\/\1>/g)) {
    assert.equal(match[1], 'button', match[2]);
    assert.equal(match[3].replace(/<svg.*?<\/svg>|<span[^>]*><\/span>/g, '').trim(), '', match[2] + ': a button with text needs no title');
    assert.match(match[0], new RegExp('aria-label="' + match[2].replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '"'), 'its name stays when titles are turned off');
  }
  for (const name of ['modals.js', 'events.js', 'export-ui.js', 'retention-days.js', 'filesystem-ceiling.js']) assert.doesNotMatch(js(name), /\btitle="|\.title = /, name);
}

// A small page for dialogs.js: attributes, listeners and the few selectors it uses.
function makeEnv(stored) {
  const listeners = {}, store = new Map(stored ? [['simplenvr-hints', stored]] : []), page = {titled: [], popovers: [], modals: []};
  const element = attrs => ({
    attrs: {...attrs}, getAttribute(name) { return this.attrs[name] ?? null; }, setAttribute(name, value) { this.attrs[name] = String(value); }, removeAttribute(name) { delete this.attrs[name]; },
    closest(selector) { assert.equal(selector, '[title]'); return 'title' in this.attrs ? this : null; }
  });
  const documentElement = element({});
  const context = vm.createContext({
    localStorage: {getItem: key => store.get(key) ?? null, setItem(key, value) { store.set(key, value); }},
    document: {
      documentElement,
      addEventListener(type, fn) { listeners[type] = fn; },
      querySelectorAll(selector) {
        if (selector === '[data-title]') return page.titled.filter(node => 'data-title' in node.attrs);
        if (selector === 'details.hint[open], details.menu[open]') return page.popovers.filter(node => node.open);
        assert.equal(selector, '.modal.active'); return page.modals.filter(modal => modal.open);
      }
    }
  });
  vm.runInContext(js('dialogs.js'), context, {filename: 'dialogs.js'});
  return {context, listeners, store, page, element, documentElement};
}

function helpCanBeTurnedOffAndOn() {
  const env = makeEnv(), button = env.element({title: 'Cameras', 'aria-label': 'Cameras'});
  env.page.titled.push(button);
  env.listeners.mouseover({target: button});
  assert.equal(button.attrs.title, 'Cameras', 'on by default');
  assert.equal(env.documentElement.attrs['data-hints'], undefined);

  env.context.setHintsEnabled(false);
  assert.equal(env.documentElement.attrs['data-hints'], 'off'); assert.equal(env.store.get('simplenvr-hints'), 'off');
  assert.match(css, /:root\[data-hints="off"\] \.hint \{ display: none; \}/);
  env.listeners.mouseover({target: button});
  assert.equal(button.attrs.title, undefined); assert.equal(button.attrs['aria-label'], 'Cameras', 'screen readers keep the name');
  button.setAttribute('title', 'Changed'); env.listeners.mouseover({target: button});
  assert.equal(button.attrs.title, undefined, 'a title set later goes as well');

  env.context.setHintsEnabled(true);
  assert.equal(button.attrs.title, 'Changed'); assert.equal(env.documentElement.attrs['data-hints'], undefined);
  assert.equal(makeEnv('off').documentElement.attrs['data-hints'], 'off', 'the choice is remembered');
}

function escapeClosesWhatIsOnTop() {
  const env = makeEnv(), closed = [];
  const modal = (name, zIndex) => { const item = {open: true, style: {zIndex}, querySelector: () => ({click() { item.open = false; closed.push(name); }})}; env.page.modals.push(item); return item; };
  const hint = {open: true, contains: node => node === 'inside'};
  modal('cameras', ''); modal('mode', ''); modal('confirm', '10001'); env.page.modals.unshift(env.page.modals.pop());
  env.page.popovers.push(hint);
  env.listeners.click({target: 'inside'}); assert.equal(hint.open, true, 'a click in the help keeps it open');
  const escape = () => env.listeners.keydown({key: 'Escape'});
  escape(); assert.equal(hint.open, false); assert.deepEqual(closed, [], 'help first');
  escape(); escape(); escape(); escape();
  assert.deepEqual(closed, ['confirm', 'mode', 'cameras']);
  hint.open = true; env.listeners.click({target: 'elsewhere'}); assert.equal(hint.open, false, 'a click elsewhere closes the help');
}

const tests = [
  ['dialogs.css and dialogs.js are loaded once, in order', filesAreLinkedOnceInOrder],
  ['every dialog has the same frame', everyDialogHasTheSameFrame],
  ['the Event Log keeps its filters and buttons', eventLogKeepsItsControls],
  ['Settings shows the version', settingsShowTheVersion],
  ['only icon buttons have a title', titlesAreOnlyOnIconButtons],
  ['help can be turned off and on', helpCanBeTurnedOffAndOn],
  ['Escape closes what is on top', escapeClosesWhatIsOnTop]
];
let failed = 0;
console.log('TAP version 13');
tests.forEach(([name, run], index) => {
  try { run(); console.log('ok ' + (index + 1) + ' - ' + name); }
  catch (error) { failed++; console.log('not ok ' + (index + 1) + ' - ' + name); console.error(error.stack || error); }
});
console.log('1..' + tests.length);
if (failed) process.exitCode = 1;
