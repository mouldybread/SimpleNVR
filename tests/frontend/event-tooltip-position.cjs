'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const root = path.join(__dirname, '..', '..');
const script = fs.readFileSync(path.join(root, 'web', 'static', 'js', 'playback-canvas.js'), 'utf8');
const plain = value => JSON.parse(JSON.stringify(value));

class El {
  constructor(tag) { this.tagName = tag; this.children = []; this.parent = null; this.style = {}; this.textContent = ''; this.id = ''; }
  appendChild(node) { node.parent = this; this.children.push(node); return node; }
  remove() { if (this.parent) { this.parent.children = this.parent.children.filter(child => child !== this); this.parent = null; } }
}

function makeContext(size, view) {
  const body = new El('body');
  class Measured extends El {
    getBoundingClientRect() { return this.id === 'event-tooltip' ? {left: 0, top: 0, width: size.width, height: size.height} : {left: 0, top: 0, width: 0, height: 0}; }
  }
  const text = (tag, content, css) => { const node = new Measured(tag); node.textContent = content; if (css) node.style.cssText = css; return node; };
  const context = vm.createContext({
    console,
    window: view,
    document: {body, createElement: tag => new Measured(tag)},
    eventTextElement: text,
    eventIconName: () => 'bell',
    eventIconLine: (tag, icon, content, css) => text(tag, content, css),
    eventLeadInText: () => 'lead',
    eventTriggerTimeText: () => 'time'
  });
  vm.runInContext('let eventTooltip = null;', context);
  vm.runInContext(script, context, {filename: 'playback-canvas.js'});
  return {context, body};
}

function placementKeepsTheBoxInsideTheViewport() {
  const {context} = makeContext({width: 0, height: 0}, {});
  const place = (...args) => plain(context.eventTooltipPosition(...args));
  assert.deepEqual(place(100, 100, 200, 100, 1000, 800), {left: 110, top: 110, maxHeight: 784}, 'fits below and right');
  assert.deepEqual(place(100, 700, 200, 300, 1000, 800), {left: 110, top: 390, maxHeight: 784}, 'flips above near the bottom');
  assert.deepEqual(place(900, 100, 200, 100, 1000, 800), {left: 690, top: 110, maxHeight: 784}, 'flips left near the right edge');
  assert.deepEqual(place(900, 700, 200, 300, 1000, 800), {left: 690, top: 390, maxHeight: 784}, 'flips both ways in the corner');
  assert.deepEqual(place(100, 100, 200, 900, 1000, 800), {left: 110, top: 8, maxHeight: 784}, 'taller than the viewport is pinned to the top margin');
  assert.deepEqual(place(100, 100, 200, 100, 150, 800), {left: 8, top: 110, maxHeight: 784}, 'wider than the viewport is pinned to the left margin');
  for (const [x, y] of [[0, 0], [999, 799], [500, 790], [990, 400], [5, 795]]) {
    const box = place(x, y, 250, 400, 1000, 800);
    assert.ok(box.left >= 8 && box.left + 250 <= 992, 'inside horizontally at ' + x + ',' + y);
    assert.ok(box.top >= 8 && box.top + 400 <= 792, 'inside vertically at ' + x + ',' + y);
  }
}

function tooltipIsMovedInsideTheViewportWhenShown() {
  const sample = {label: 'a', camera_name: 'c', start_time: 't', duration_seconds: 5};
  const group = Array.from({length: 7}, (_, index) => ({...sample, label: 'e' + index}));
  group.forEach(event => { event._cluster = group; });
  const {context, body} = makeContext({width: 250, height: 400}, {innerWidth: 1000, innerHeight: 800});
  context.showEventTooltip(group[0], 100, 700);
  assert.equal(body.children.length, 1);
  let tooltip = body.children[0];
  assert.equal(tooltip.id, 'event-tooltip');
  assert.equal(tooltip.style.left, '110px'); assert.equal(tooltip.style.top, '290px', 'a tall tooltip near the bottom goes above the pointer');
  assert.ok(tooltip.style.cssText.includes('max-height:calc(100vh - 16px)'));
  context.showEventTooltip(group[0], 100, 100);
  assert.equal(body.children.length, 1, 'the old tooltip is replaced');
  tooltip = body.children[0];
  assert.equal(tooltip.style.left, '110px'); assert.equal(tooltip.style.top, '110px', 'with room it stays below and right');
  context.showEventTooltip(group[0], 950, 100);
  assert.equal(body.children[0].style.left, '690px', 'near the right edge it goes left of the pointer');
}

function tooltipStaysWhereItWasPutWhenNothingCanBeMeasured() {
  const sample = {label: 'a', camera_name: 'c', start_time: 't', duration_seconds: 5};
  for (const [size, view] of [[{width: 0, height: 0}, {innerWidth: 1000, innerHeight: 800}], [{width: 250, height: 400}, {}]]) {
    const {context, body} = makeContext(size, view);
    context.showEventTooltip(sample, 100, 700);
    assert.equal(body.children[0].style.left, '110px'); assert.equal(body.children[0].style.top, '710px');
  }
}

const tests = [
  ['placement keeps the box inside the viewport', placementKeepsTheBoxInsideTheViewport],
  ['tooltip is moved inside the viewport when shown', tooltipIsMovedInsideTheViewportWhenShown],
  ['tooltip stays where it was put when nothing can be measured', tooltipStaysWhereItWasPutWhenNothingCanBeMeasured]
];

let failed = 0;
console.log('TAP version 13');
tests.forEach(([name, run], index) => {
  try { run(); console.log('ok ' + (index + 1) + ' - ' + name); }
  catch (error) { failed++; console.log('not ok ' + (index + 1) + ' - ' + name); console.error(error.stack || error); }
});
console.log('1..' + tests.length);
if (failed) process.exitCode = 1;
