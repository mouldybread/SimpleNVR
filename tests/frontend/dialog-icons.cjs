'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..', '..');
const read = (...parts) => fs.readFileSync(path.join(root, ...parts), 'utf8');
const context = vm.createContext({});
vm.runInContext(read('web', 'static', 'js', 'icons.js'), context, {filename: 'icons.js'});
const known = name => vm.runInContext('iconKnown(' + JSON.stringify(name) + ')', context);
const names = (source, pattern) => Array.from(source.matchAll(pattern), match => match[1]);

function scriptIconNamesExist() {
  const used = names(read('web', 'static', 'js', 'modals.js'), /iconSvgMarkup\('([a-z0-9-]+)'/g);
  assert.ok(used.length >= 5, 'the Cameras dialog uses icons');
  for (const name of used) assert.ok(known(name), 'modals.js uses an unknown icon: ' + name);
  const toast = names(read('web', 'static', 'js', 'toast.js'), /(?:success|error|warning|info): '([a-z0-9-]+)'/g);
  assert.deepEqual(toast, ['check', 'circle-x', 'triangle-alert', 'info']);
  for (const name of toast) assert.ok(known(name), 'toast.js uses an unknown icon: ' + name);
}

function templateIconNamesExist() {
  for (const file of ['index.html', 'cameras.html']) {
    const source = read('web', 'templates', file);
    for (const name of names(source, /icons\.svg#i-([a-z0-9-]+)"/g)) assert.ok(known(name), file + ' uses an unknown icon: ' + name);
  }
}

function dragHandleIsAnIcon() {
  const cameras = read('web', 'templates', 'cameras.html');
  assert.match(cameras, /<div class="drag-handle" draggable="true"><svg class="icon"[^>]*><use href="\/static\/icons\.svg#i-grip-vertical"\/><\/svg><\/div>/);
  assert.ok(!cameras.includes('\u22ee'), 'the text drag handle is gone');
}

function dropdownCaretIsAnIcon() {
  const source = read('web', 'static', 'js', 'playback-camera-date.js');
  assert.ok(source.includes("iconSvgMarkup('chevron-down')"));
  assert.ok(!source.includes('&#9660;'));
}

function hiddenSectionAndDeleteDialogsUseIcons() {
  const index = read('web', 'templates', 'index.html');
  for (const name of ['camera', 'chevron-down', 'link', 'plus', 'check', 'video']) assert.ok(index.includes('#i-' + name + '"'), name);
  assert.equal((index.match(/#i-triangle-alert"/g) || []).length, 3, 'all three confirmation dialogs show the warning icon');
}

function legacyAppScriptIsGone() {
  assert.equal(fs.existsSync(path.join(root, 'web', 'static', 'app.js')), false);
}

const tests = [
  ['dialog and toast icon names exist in the sprite', scriptIconNamesExist],
  ['template icon names exist in the sprite', templateIconNamesExist],
  ['the camera drag handle is an icon', dragHandleIsAnIcon],
  ['the camera dropdown caret is an icon', dropdownCaretIsAnIcon],
  ['the hidden section and delete dialogs use icons', hiddenSectionAndDeleteDialogsUseIcons],
  ['the unused legacy app.js is deleted', legacyAppScriptIsGone]
];

let failed = 0;
console.log('TAP version 13');
tests.forEach(([name, run], index) => {
  try { run(); console.log('ok ' + (index + 1) + ' - ' + name); }
  catch (error) { failed++; console.log('not ok ' + (index + 1) + ' - ' + name); console.error(error.stack || error); }
});
console.log('1..' + tests.length);
if (failed) process.exitCode = 1;
