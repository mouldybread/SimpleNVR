'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..', '..');
const read = (...p) => fs.readFileSync(path.join(root, ...p), 'utf8');
const html = read('web', 'templates', 'index.html');
const readme = read('README.md');

const attr = (tag, name) => { const m = tag.match(new RegExp('\\s' + name + '="([^"]*)"')); return m ? m[1] : null; };
const exportMatch = html.match(/<button\b[^>]*\bid="download-btn"[^>]*>([\s\S]*?)<\/button>/);
const eventsMatch = html.match(/<button\b[^>]*onclick="openEventsModal\(\)"[^>]*>[\s\S]*?<\/button>/);
const camerasMatch = html.match(/<button\b[^>]*onclick="openCameraSettings\(\);"[^>]*>[\s\S]*?<\/button>/);
const mqttMatch = html.match(/<button\b[^>]*onclick="openMQTTSettings\(\);"[^>]*>[\s\S]*?<\/button>/);

function theButtonsExist() {
  for (const m of [exportMatch, eventsMatch, camerasMatch, mqttMatch]) assert.ok(m);
  assert.equal((html.match(/id="download-btn"/g) || []).length, 1);
}

function singleEntryPoint() {
  assert.equal((html.match(/toggleExportPanel\(\)/g) || []).length, 1, 'only one control opens the export panel');
  assert.doesNotMatch(html, /⬇/);
  assert.doesNotMatch(html, />[^<]*Export range<\/button>/, 'no text button labelled Export range');
}

function emojiButtonMarkup() {
  const tag = exportMatch[0];
  assert.match(exportMatch[1], /^<svg class="icon icon-lg" aria-hidden="true" focusable="false"><use href="\/static\/icons\.svg#i-upload"\/><\/svg>$/);
  assert.equal(attr(tag, 'type'), 'button');
  assert.equal(attr(tag, 'title'), 'Export range');
  assert.equal(attr(tag, 'aria-label'), 'Export range');
  assert.equal(attr(tag, 'aria-controls'), 'export-panel');
  assert.equal(attr(tag, 'aria-expanded'), 'false');
  assert.equal(attr(tag, 'onclick'), 'toggleExportPanel()');
  assert.equal(attr(tag.replace(/<svg[\s\S]*$/, ''), 'class'), null, 'no text-button class');
  assert.equal(attr(tag, 'style'), attr(mqttMatch[0], 'style'), 'same style as the other emoji buttons');
  assert.equal(attr(tag, 'style'), attr(eventsMatch[0], 'style'));
}

function placedBesideEvents() {
  const eventsEnd = eventsMatch.index + eventsMatch[0].length;
  assert.match(html.slice(eventsEnd, exportMatch.index), /^\s*$/, 'the export button directly follows Events');
  assert.ok(exportMatch.index < camerasMatch.index, 'the export button comes before Cameras');
  const transport = html.match(/<div class="header-transport-box"[^>]*>([\s\S]*?)<\/div>/);
  assert.ok(transport && !transport[1].includes('download-btn'), 'the playback box no longer holds the export button');
  assert.ok(html.indexOf('id="fullscreen-btn"') < exportMatch.index);
}

function clickRunsTheSameHandler() {
  let calls = 0;
  const context = vm.createContext({ toggleExportPanel() { calls++; } });
  vm.runInContext(attr(exportMatch[0], 'onclick'), context);
  assert.equal(calls, 1);
}

function panelStillPresent() {
  assert.match(html, /id="export-panel"/);
  assert.match(html, /<h2 id="export-panel-title">Export range<\/h2>/);
  assert.match(html, /onclick="closeExportPanel\(\)"/);
}

function docsDescribeTheNewButton() {
  assert.doesNotMatch(readme, /Export range in the playback toolbar/);
  assert.ok(readme.includes('Export range'));
}

for (const t of [theButtonsExist, singleEntryPoint, emojiButtonMarkup, placedBesideEvents, clickRunsTheSameHandler, panelStillPresent, docsDescribeTheNewButton]) t();
console.log('PASS export button: single upload-icon entry point after Events, title/aria-label, same style and handler, panel intact, docs updated');
