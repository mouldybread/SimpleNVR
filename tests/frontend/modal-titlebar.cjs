'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..', '..');
const read = (...parts) => fs.readFileSync(path.join(root, ...parts), 'utf8');
const css = read('web', 'static', 'modal-titlebar.css');
const indexHtml = read('web', 'templates', 'index.html');
const modals = read('web', 'static', 'js', 'modals.js');
const events = read('web', 'static', 'js', 'events.js');
const session = read('web', 'static', 'js', 'session-settings.js');
const mqtt = read('web', 'static', 'js', 'mqtt-settings.js');
const CLOSE_THEN_TITLE = /<span class="close"[^>]*>&times;<\/span>\s*<h2/;

function stylesheetIsLinkedOnceAfterTheMainOne() {
  const links = Array.from(indexHtml.matchAll(/<link rel="stylesheet" href="([^"]+)">/g)).map(match => match[1]);
  assert.equal(links.filter(href => href === '/static/modal-titlebar.css').length, 1);
  assert.ok(links.indexOf('/static/modal-titlebar.css') > links.indexOf('/static/style.css'), 'it must come after style.css to win');
}

function cssPutsTheCloseButtonTopRightLevelWithTheTitle() {
  assert.match(css, /\.modal-content > \.close \{[^}]*position: absolute;[^}]*right: 20px;/);
  assert.match(css, /\.modal-content > \.close \+ h2 \{[^}]*padding-right: 40px;/);
}

function everyStaticModalHasTheCloseButtonThenTheTitle() {
  for (const id of ['live-modal', 'retention-modal', 'delete-recordings-modal', 'delete-cameras-modal', 'clear-events-modal']) {
    const start = indexHtml.indexOf('id="' + id + '"');
    assert.ok(start >= 0, id + ' exists');
    assert.match(indexHtml.slice(start, start + 600), CLOSE_THEN_TITLE, id + ' has the close button directly before its title');
  }
}

function scriptBuiltModalsHaveTheCloseButtonThenTheTitle() {
  assert.equal((modals.match(new RegExp(CLOSE_THEN_TITLE.source, 'g')) || []).length, 3, 'live feed, recording mode and cameras dialogs');
  assert.ok(modals.includes("<h2>${iconSvgMarkup('video', 'icon-lg')} Cameras</h2>"), 'the Cameras dialog has a title with its icon');
  assert.match(session, /content\.appendChild\(close\);\s*content\.appendChild\(sessionSettingsNode\('h2'/);
}

function eventLogHasTheTitleAboveItsFilters() {
  assert.match(events, /<span class="close" id="close-events-modal">&times;<\/span>\s*<h2>\$\{iconSvgMarkup\('clipboard-list', 'icon-lg'\)\} Event Log<\/h2>/, 'the close button is followed by the title, with its icon');
  const title = events.indexOf('Event Log</h2>');
  const filters = events.indexOf('id="events-filter-camera"');
  const refresh = events.indexOf('id="refresh-events-btn"');
  assert.ok(title > 0 && filters > title && refresh > filters, 'title, then the drop downs, then the buttons');
  const row = events.slice(events.lastIndexOf('<div', filters), refresh);
  assert.ok(!row.includes('<h2'), 'the title is not inside the filter row');
  assert.match(events, /<div style="flex: 1;"><\/div>\s*<button id="(?:clear-all-events-btn|clear-filters-btn)"/, 'a spacer keeps the buttons on the right');
}

function eventLogClearButtonsAreDistinct() {
  assert.match(events, /<button id="clear-filters-btn"[^>]*>Reset Filters<\/button>/, 'the filter reset button is labelled Reset Filters');
  assert.doesNotMatch(events, /<button id="clear-filters-btn"[^>]*>\s*Clear\s*<\/button>/, 'the filter reset button is not labelled just Clear');
  assert.match(events, /<button id="clear-all-events-btn"[^>]*>[^<]*Clear All Events<\/button>/, 'the Event Log has a Clear All Events button');
  assert.match(events, /getElementById\('clear-all-events-btn'\)\.onclick = \(\) => openClearEventsModal\(\)/, 'it opens the existing confirmation dialog');
  assert.match(events, /getElementById\('clear-filters-btn'\)\.onclick = clearFilters/, 'Reset Filters only resets filters');
}

class El {
  constructor(tag) {
    this.tagName = tag; this.children = []; this.parentNode = null; this.style = {}; this.listeners = {};
    this.id = ''; this.className = ''; this.textContent = ''; this.value = ''; this.checked = false; this.disabled = false;
    this.attrs = {}; this.classes = new Set();
    this.classList = {add: name => this.classes.add(name), remove: name => this.classes.delete(name)};
  }
  appendChild(node) { node.parentNode = this; this.children.push(node); return node; }
  setAttribute(name, value) { this.attrs[name] = value; }
  addEventListener(type, fn) { this.listeners[type] = fn; }
  find(id) {
    if (this.id === id) return this;
    for (const child of this.children) { const found = child.find(id); if (found) return found; }
    return null;
  }
}

async function mqttCheckboxIsGreenAndFooterButtonsMatch() {
  const body = new El('body');
  const saved = {enabled: true, broker: 'tcp://b:1883', username: '', password_set: false, topic_prefix: 'camera', default_duration_seconds: 30, connected: true};
  const context = vm.createContext({
    console,
    document: {body, createElement: tag => new El(tag), getElementById: id => body.find(id)},
    fetch: () => Promise.resolve({ok: true, status: 200, json: () => Promise.resolve(saved), text: () => Promise.resolve('')}),
    setTimeout() { return 1; }, clearTimeout() {}
  });
  vm.runInContext(mqtt, context, {filename: 'mqtt-settings.js'});
  context.openMQTTSettings();
  for (let i = 0; i < 10; i++) await new Promise(resolve => setImmediate(resolve));
  assert.ok(body.find('mqtt-settings-enabled').style.cssText.includes('accent-color: var(--accent)'), 'Enabled is green');
  const size = css => [/padding: [^;]+;/.exec(css)[0], /font-size: [^;]+;/.exec(css)[0], /line-height: [^;]+;/.exec(css)[0], /box-sizing: [^;]+;/.exec(css)[0], /border: 1px/.test(css)];
  const saveStyle = body.find('mqtt-settings-save').style.cssText, refreshStyle = body.find('mqtt-settings-refresh').style.cssText;
  assert.deepEqual(size(saveStyle), size(refreshStyle), 'Save and Refresh status have the same size');
}

const tests = [
  ['stylesheet is linked once, after the main one', stylesheetIsLinkedOnceAfterTheMainOne],
  ['css puts the close button top right, level with the title', cssPutsTheCloseButtonTopRightLevelWithTheTitle],
  ['every static modal has the close button then the title', everyStaticModalHasTheCloseButtonThenTheTitle],
  ['script-built modals have the close button then the title', scriptBuiltModalsHaveTheCloseButtonThenTheTitle],
  ['Event Log has the title above its filters', eventLogHasTheTitleAboveItsFilters],
  ['Event Log Reset Filters and Clear All Events buttons are distinct', eventLogClearButtonsAreDistinct],
  ['MQTT Enabled checkbox is green and footer buttons match', mqttCheckboxIsGreenAndFooterButtonsMatch]
];

(async () => {
  let count = 0, failed = 0;
  console.log('TAP version 13');
  for (const [name, run] of tests) {
    count++;
    try { await run(); console.log('ok ' + count + ' - ' + name); }
    catch (error) { failed++; console.log('not ok ' + count + ' - ' + name); console.error(error.stack || error); }
  }
  console.log('1..' + count);
  if (failed) process.exitCode = 1;
})().catch(error => { console.error(error); process.exitCode = 1; });
