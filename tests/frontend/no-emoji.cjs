'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.join(__dirname, '..', '..');

// Code point ranges the emoji sweep for the vector icons work looked for.
const RANGES = [
  [0x2190, 0x21FF], // arrows
  [0x2300, 0x23FF], // miscellaneous technical
  [0x25A0, 0x25FF], // geometric shapes
  [0x2600, 0x26FF], // miscellaneous symbols
  [0x2700, 0x27BF], // dingbats
  [0x27F0, 0x27FF], [0x2900, 0x297F], [0x2B00, 0x2BFF], // more arrows and symbols
  [0x1F000, 0x1FAFF] // emoji and pictographs
];
// Zero width joiner, variation selector, the information source and the vertical ellipsis.
const SINGLE = new Set([0x200D, 0xFE0F, 0x2139, 0x22EE]);
const isSymbol = cp => SINGLE.has(cp) || RANGES.some(([low, high]) => cp >= low && cp <= high);

function findings(name, text) {
  const found = [];
  text.split(/\r?\n/).forEach((line, index) => {
    const where = name + ':' + (index + 1);
    for (const ch of line) {
      const cp = ch.codePointAt(0);
      if (cp > 0x7F && isSymbol(cp)) found.push(where + ' U+' + cp.toString(16).toUpperCase());
    }
    for (const m of line.matchAll(/&#(?:x([0-9a-f]+)|([0-9]+));/gi)) {
      const cp = m[1] ? parseInt(m[1], 16) : parseInt(m[2], 10);
      if (isSymbol(cp)) found.push(where + ' entity ' + m[0]);
    }
    for (const m of line.matchAll(/\\u\{([0-9a-f]+)\}|\\u([0-9a-f]{4})/gi)) {
      const cp = parseInt(m[1] || m[2], 16);
      if (isSymbol(cp) || (cp >= 0xD800 && cp <= 0xDBFF)) found.push(where + ' escape ' + m[0]);
    }
  });
  return found;
}

const TEXT = new Set(['.html', '.js', '.css', '.svg', '.json', '.txt', '.md']);
const walk = dir => fs.readdirSync(dir, {withFileTypes: true}).flatMap(entry => {
  const full = path.join(dir, entry.name);
  return entry.isDirectory() ? walk(full) : [full];
});
const rel = file => path.relative(root, file).split(path.sep).join('/');
const scan = files => files.flatMap(file => findings(rel(file), fs.readFileSync(file, 'utf8')));

function theDetectorFindsWhatTheSweepFound() {
  for (const sample of ['\u{1F4F9}', '\u{1F5D1}\uFE0F', '\u23F1\uFE0F', '\u25B6\uFE0F', '\u2713', '\u2717', '\u26A0', '\u2139', '\u22EE', '\u26F6', '\u2B07', '\u27A1']) {
    assert.ok(findings('sample', 'a ' + sample + ' b').length > 0, 'missed U+' + sample.codePointAt(0).toString(16));
  }
  for (const text of ['&#9660;', '&#x25BC;', "'\\u2713'", "'\\u{1F4CB}'", "'\\uD83D\\uDCCB'"]) assert.ok(findings('sample', text).length > 0, 'missed ' + text);
}

function theDetectorLeavesTheAllowedMarksAlone() {
  assert.deepEqual(findings('sample', '&times; \u00d7 \u2014 \u2500\u2500\u2500 &#215; \\u00d7 &mdash;'), []);
}

function theInterfaceHasNoEmojiOrSymbols() {
  const login = path.join(root, 'cmd', 'simplenvr', 'login_page.go');
  assert.ok(fs.existsSync(login), 'the login page source exists');
  const files = walk(path.join(root, 'web')).filter(file => TEXT.has(path.extname(file).toLowerCase())).concat([login]);
  assert.ok(files.length > 20, 'the scan covers the web folder');
  assert.deepEqual(scan(files), []);
}

function theDocsNameButtonsInText() {
  assert.deepEqual(scan(['README.md', 'docs/ESPHOME.md', 'docs/MQTT_EVENTS.md'].map(file => path.join(root, file))), []);
}

const tests = [
  ['the detector finds what the sweep found', theDetectorFindsWhatTheSweepFound],
  ['the detector leaves the allowed marks alone', theDetectorLeavesTheAllowedMarksAlone],
  ['the interface and login page have no emoji or symbols', theInterfaceHasNoEmojiOrSymbols],
  ['the README and docs name buttons in text', theDocsNameButtonsInText]
];

let failed = 0;
console.log('TAP version 13');
tests.forEach(([name, run], index) => {
  try { run(); console.log('ok ' + (index + 1) + ' - ' + name); }
  catch (error) { failed++; console.log('not ok ' + (index + 1) + ' - ' + name); console.error(error.stack || error); }
});
console.log('1..' + tests.length);
if (failed) process.exitCode = 1;
