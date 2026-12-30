'use strict';
// logo.js draws the glow: brighter on the side of the pointer without moving, without visible colour steps, ten times a
// second, not in a hidden page, and as a still picture with reduced motion.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const source = fs.readFileSync(path.join(__dirname, '..', '..', 'web/static/js/logo.js'), 'utf8');
const LARGE = 330, SMALL = 66, NEON = ['#22d3ee', '#c06bff', '#ff4fd8', '#39ff9c'];

// The script runs as a function with its own page objects: in a vm context every use of Math is slow, and this test draws
// many frames. Only the check for colour steps needs the large size of the sign-in page.
function load(reduced, SIZE = SMALL) {
  const listeners = {}, t = { listeners, now: 1000, draws: 0, timer: null, colours: [...NEON] };
  const canvas = {
    offsetWidth: SIZE,
    getContext: () => ({
      createImageData: (width, height) => ({ width, data: new Uint8ClampedArray(4 * width * height) }),
      putImageData(image) { t.draws++; t.data = Uint8ClampedArray.from(image.data); },
    }),
  };
  const logo = {
    querySelector: selector => { assert.equal(selector, 'canvas'); return canvas; },
    addEventListener(type, listener) { listeners[type] = listener; },
    getBoundingClientRect: () => ({ left: 100, top: 50, width: 135, height: 135 }),
  };
  t.document = { hidden: false, querySelectorAll: () => [logo] };
  const page = {
    document: t.document, window: { devicePixelRatio: 1 }, matchMedia: () => ({ matches: reduced }), performance: { now: () => t.now },
    getComputedStyle: () => ({ getPropertyValue: name => ' ' + t.colours[name.slice(-1) - 1] }),
    clearTimeout() { t.timer = null; }, setTimeout: (run, ms) => { t.timer = { run, ms }; },
  };
  const random = Math.random;
  Math.random = () => 0.31; // read once, when the script starts
  try { new Function(...Object.keys(page), source)(...Object.values(page)); } finally { Math.random = random; }
  t.run = (times = 1) => { while (times--) { t.now += t.timer.ms; t.timer.run(); } };
  // Light added to the page on one side.
  t.side = (x, y) => {
    let sum = 0;
    for (let row = 0; row < SIZE; row++) for (let column = 0; column < SIZE; column++) {
      if ((column - SIZE / 2) * x + (row - SIZE / 2) * y > 0) sum += t.data[4 * (row * SIZE + column) + 3];
    }
    return sum;
  };
  t.pixel = (column, row) => [...t.data.slice(4 * (row * SIZE + column), 4 * (row * SIZE + column) + 4)];
  return t;
}

let t = load(false);
const calm = t.side(1, 0) / t.side(-1, 0);
assert.ok(calm > 0.7 && calm < 1.4, `fairly even without the pointer: ${calm}`);
assert.equal(t.timer.ms, 100, 'ten steps a second');

for (const [x, y] of [[1, 0], [-1, 0], [0, 1], [0, -1]]) {
  t = load(false);
  t.now += 40;
  t.listeners.pointermove({ clientX: 167.5 + 80 * x, clientY: 117.5 + 80 * y });
  assert.equal(t.timer.ms, 33, 'faster while the side changes');
  t.run(30);
  assert.ok(t.side(x, y) > 1.6 * t.side(-x, -y), `brighter towards ${x}, ${y}`);
  assert.equal(t.timer.ms, 100, 'slow again once it has settled');
  assert.ok(t.pixel(SMALL / 2, SMALL / 2)[3] < 90, 'the middle stays dark: the glow has not moved there');
  t.listeners.pointerleave();
  t.run(40);
  const ratio = t.side(x, y) / t.side(-x, -y);
  assert.ok(ratio > 0.7 && ratio < 1.4, `even again after the pointer left: ${ratio}`);
}

// No colour steps: where the fade is slowest, neighbouring points differ instead of forming flat bands (up to 70 points wide
// when the browser made the fade).
t = load(false, LARGE);
let longest = 0;
for (let row = 60; row < LARGE - 60; row++) {
  let run = 1;
  for (let column = 1; column < LARGE; column++) {
    const here = t.pixel(column, row), before = t.pixel(column - 1, row);
    if (here[3] > 1 && here[3] < 200 && here.join() === before.join()) longest = Math.max(longest, ++run); else run = 1;
  }
}
assert.ok(longest <= 10, `flat run of ${longest} points`);
for (const at of [0, 4 * LARGE - 4, 4 * LARGE * (LARGE - 1)]) assert.equal(t.data[at + 3], 0, 'nothing at the corners, so no visible edge');

let draws = t.draws;
t.document.hidden = true;
t.run(5);
assert.equal(t.draws, draws, 'no work in a hidden page');

t = load(true);
const first = t.data;
t.listeners.pointermove({ clientX: 247, clientY: 117 });
assert.equal(t.draws, 1, 'reduced motion: the pointer changes nothing');
assert.equal(t.timer.ms, 1000);
t.run(3);
assert.deepEqual(t.data, first, 'reduced motion: a still picture');
t.colours.fill('#0797b8');
t.run();
assert.notDeepEqual(t.data, first, 'but it follows a change of theme');
console.log('PASS logo: brighter towards the pointer, no flat colour steps, ten steps a second, nothing in a hidden page, still with reduced motion');
