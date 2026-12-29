'use strict';
// logo.js: the glow follows the pointer and springs back, its animations advance ten times a second instead of on every
// frame, and with reduced motion nothing moves.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = fs.readFileSync(path.join(__dirname, '..', '..', 'web/static/js/logo.js'), 'utf8');

function load(reduced) {
  const listeners = {}, style = {}, timers = [];
  const animation = { playState: 'running', currentTime: 2100, pause() { this.playState = 'paused'; } };
  const logo = {
    style: { setProperty(name, value) { style[name] = value; } },
    addEventListener(type, listener) { listeners[type] = listener; },
    getBoundingClientRect: () => ({ left: 100, top: 50, width: 90, height: 90 }),
    getAnimations: options => { assert.equal(options.subtree, true, 'the animations are on the layers inside'); return [animation]; },
  };
  const document = { hidden: false, querySelectorAll: () => [logo] };
  vm.runInNewContext(source, {
    document, parseFloat, getComputedStyle: () => ({ fontSize: '100px' }), matchMedia: () => ({ matches: reduced }),
    setInterval: (step, ms) => { timers.push({ step, ms }); },
  });
  return { listeners, style, timers, animation, document };
}

let t = load(false);
t.listeners.pointermove({ clientX: 195, clientY: 75 });
assert.deepEqual(t.style, { '--pull-x': '0.500em', '--pull-y': '-0.200em', '--pull': '0.750' }, 'pulled right and up, measured from the centre');
t.listeners.pointerleave();
assert.deepEqual(t.style, { '--pull-x': '0.000em', '--pull-y': '0.000em', '--pull': '0.000' }, 'springs back');

assert.equal(t.timers.length, 1);
assert.equal(t.timers[0].ms, 100);
t.timers[0].step();
assert.equal(t.animation.currentTime, 2200, 'moves on at normal speed');
t.document.hidden = true;
t.timers[0].step();
assert.equal(t.animation.currentTime, 2200, 'no work in a hidden page');
t.document.hidden = false;
t.animation.playState = 'idle';
t.timers[0].step();
assert.equal(t.animation.currentTime, 2200, 'a cancelled animation is not started again');

t = load(true);
assert.deepEqual([Object.keys(t.listeners), t.timers], [[], []], 'reduced motion: nothing follows, nothing steps');
console.log('PASS logo: pull and spring back, ten steps a second, still in a hidden page and with reduced motion');
