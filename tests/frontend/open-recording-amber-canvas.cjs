'use strict';
const assert = require('node:assert/strict'), fs = require('node:fs'), vm = require('node:vm');

// The unplayable part of an open block on the real timeline script (issue 53): drawn amber from the theme variable
// --warn-text, at least three pixels wide with a gap of the background colour either side, and a click on it is ignored
// while a click anywhere else still seeks. The harness is the one of timeline-canvas.cjs.
class Element {
  constructor(tag) { this.tagName = tag.toUpperCase(); this.children = []; this.style = {}; this.parent = null; this.text = ''; this.attrs = {}; }
  setAttribute(name, value) { this.attrs[name] = String(value); }
  set textContent(value) { this.text = String(value); this.children = []; }
  get textContent() { return this.text + this.children.map(child => child.textContent).join(''); }
  appendChild(child) { child.parent = this; this.children.push(child); return child; }
  remove() { if (this.parent) { this.parent.children = this.parent.children.filter(child => child !== this); this.parent = null; } }
}
const body = new Element('body');
const listeners = {}, rectangles = [], fills = [], timers = new Map(), seeks = [], docListeners = {};
let timerID = 0;
const ctx = {
  fillRect(...a) { rectangles.push(a); fills.push(this.fillStyle); }, fillText() {}, measureText(s) { return { width: s.length * 5 }; },
  beginPath() {}, moveTo() {}, lineTo() {}, stroke() {}, arc() {}, fill() {}, save() {}, restore() {}, translate() {}, scale() {}
};
const rect = { left: 10, top: 20, width: 500, height: 170 };
const canvas = { offsetWidth: 1000, width: 1000, height: 85, style: {}, getContext() { return ctx; }, getBoundingClientRect() { return rect; }, addEventListener(k, fn) { listeners[k] = fn; } };
const context = vm.createContext({
  console,
  document: {
    readyState: 'loading', body, createElement: tag => new Element(tag), createElementNS: (ns, tag) => new Element(tag),
    addEventListener(type, fn) { docListeners[type] = fn; }, getElementById: id => id === 'timeline-canvas' ? canvas : null
  },
  window: { matchMedia: () => ({ addEventListener() {} }) },
  Path2D: class { constructor(d) { this.d = d; } },
  setTimeout(fn, delay) { const id = ++timerID; timers.set(id, { fn, delay }); return id; },
  clearTimeout(id) { timers.delete(id); }
});
for (const file of ['web/static/js/icons.js', 'web/static/js/events.js', 'web/static/js/timeline-geometry.js', 'web/static/js/playback-state.js', 'web/static/js/playback-camera-date.js', 'web/static/js/playback-timeline-load.js', 'web/static/js/playback-canvas.js', 'web/static/js/playback-seek-session.js', 'web/static/js/playback-video-controls.js', 'web/static/js/playback-open-recording.js']) vm.runInContext(fs.readFileSync(file, 'utf8'), context, { filename: file });
const run = code => vm.runInContext(code, context);
context.performSeek = time => seeks.push(time.getTime());
function flush() { for (const [id, timer] of [...timers]) if (timer.delay === 100) { timers.delete(id); timer.fn(); } }
function click(f) { listeners.click({ clientX: rect.left + f * rect.width, clientY: rect.top + 80 * rect.height / canvas.height }); flush(); }
context.setupTimelineControls();

const iso = ms => new Date(ms).toISOString();
run('currentDate = new Date(); timelineZoomLevel = 1; timelineOffset = 0; timelineEvents = []; allCameras = [{id:"a",name:"Front"},{id:"b",name:"Back"}]; selectedCameras = ["a"];');
const day = context.timelineViewport();
const start = day.dayStart + 10 * 3600000;
const entry = (extra = {}) => ({ camera_id: 'a', camera_name: 'Front', start_time: iso(start), end_time: iso(start + 52000), file_path: '/api/recordings/open/id1/snapshot.mp4?frags=20', size: 0, in_progress: true, open_id: 'id1', open_fragments: 20, open_duration_ms: 40000, ...extra });
const set = list => run('timelineSegments = ' + JSON.stringify(list) + ';');
const draw = () => { rectangles.length = 0; fills.length = 0; context.renderTimeline(); };
const amberIndex = color => fills.indexOf(color);
const clickAt = ms => { const view = context.timelineViewport(); click((ms - view.start) / (view.end - view.start)); };
const near = (a, b) => assert.ok(Math.abs(a - b) < 2, `${a} is not within 2 ms of ${b}`);
// An hour on screen, with the open block half an hour in.
run('timelineZoomLevel = 24; timelineOffset = ' + ((start - day.dayStart) / 3600000 - 0.5) + ';');

{
  // Drawn: amber, from where the snapshot can still be played to the end of the block, with a gap of background either side.
  set([entry()]);
  draw();
  const at = amberIndex('#ffb300');
  assert.ok(at > 0, 'the unplayable part is drawn in the warning colour');
  const view = context.timelineViewport(), amber = rectangles[at], gap = rectangles[at - 1];
  assert.equal(fills[at - 1], '#1a1a1a', 'a gap of the background colour comes first');
  assert.ok(Math.abs(amber[0] + amber[2] - (start + 52000 - view.start) / (view.end - view.start) * 1000) < 1e-6, 'it ends where the block ends');
  assert.ok(Math.abs(amber[2] - 22000 / (view.end - view.start) * 1000) < 1e-6, 'and is the last 22 s of a 52 s block (the snapshot is 40 s long)');
  assert.equal(gap[0], amber[0] - 1);
  assert.equal(gap[2], amber[2] + 2);
  assert.equal(fills.filter(color => color === '#ffb300').length, 1);
}

{
  // On a whole day it is three pixels wide at least, so it can still be seen.
  run('timelineZoomLevel = 1; timelineOffset = 0;');
  draw();
  const amber = rectangles[amberIndex('#ffb300')];
  assert.equal(amber[2], 3);
  run('timelineZoomLevel = 24; timelineOffset = ' + ((start - day.dayStart) / 3600000 - 0.5) + ';');
}

{
  // A file that has just been closed is amber all over, and nothing is amber without an open block.
  set([entry({ closing: true })]);
  draw();
  const view = context.timelineViewport(), amber = rectangles[amberIndex('#ffb300')];
  assert.ok(Math.abs(amber[2] - 52000 / (view.end - view.start) * 1000) < 1e-6);
  set([{ camera_id: 'a', start_time: iso(start), end_time: iso(start + 60000), file_path: '/recordings/a/20261110/x.mp4', size: 1 }]);
  draw();
  assert.equal(amberIndex('#ffb300'), -1);
}

{
  // The colour is the theme variable: --warn-text in the light set.
  context.document.documentElement = {};
  context.getComputedStyle = () => ({ getPropertyValue: name => name === '--warn-text' ? ' #8a5a00 ' : '' });
  set([entry()]);
  draw();
  assert.ok(amberIndex('#8a5a00') > 0, 'the light colour is drawn');
  assert.equal(amberIndex('#ffb300'), -1, 'and the dark literal is not');
  delete context.getComputedStyle; delete context.document.documentElement;
}

{
  // A click inside the amber is ignored; clicks anywhere else on the timeline still seek.
  set([entry()]);
  draw();
  seeks.length = 0;
  clickAt(start + 40000);
  clickAt(start + 30500);
  clickAt(start + 51500);
  assert.deepEqual(seeks, [], 'clicks in the amber do nothing');
  clickAt(start + 20000);
  assert.equal(seeks.length, 1);
  near(seeks[0], start + 20000);
  clickAt(start + 29000);
  near(seeks[1], start + 29000);
  clickAt(start + 600000);
  near(seeks[2], start + 600000);
}

{
  // The whole of a closed block is ignored, and a published recording of the same camera is not.
  set([entry({ closing: true })]);
  seeks.length = 0;
  clickAt(start + 10000);
  assert.deepEqual(seeks, []);
  set([entry({ closing: true }), { camera_id: 'a', start_time: iso(start - 60000), end_time: iso(start + 1000), file_path: '/recordings/a/20261110/old.mp4', size: 1 }]);
  clickAt(start + 500);
  assert.equal(seeks.length, 1, 'footage published at that time is played');
}

{
  // With two cameras, another camera's published recording at that time keeps the click.
  run('selectedCameras = ["a", "b"];');
  set([entry(), { camera_id: 'b', start_time: iso(start), end_time: iso(start + 60000), file_path: '/recordings/b/20261110/y.mp4', size: 1 }]);
  seeks.length = 0;
  clickAt(start + 40000);
  assert.equal(seeks.length, 1);
  run('selectedCameras = ["a"];');
}

console.log('Open recording amber timeline regressions passed in ' + process.env.TZ);
