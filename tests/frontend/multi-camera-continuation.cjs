'use strict';
const assert = require('node:assert/strict'), fs = require('node:fs'), vm = require('node:vm');

// Playback of several cameras goes on from file to file. The files of different cameras end at different moments, so each
// camera moves on alone, at the position of the others.
const files = ['playback-state', 'playback-camera-date', 'playback-timeline-load', 'playback-canvas', 'playback-seek-session', 'playback-video-controls'];
const source = files.map(name => fs.readFileSync('web/static/js/' + name + '.js', 'utf8')).join('');
const START = new Date(2026, 10, 10, 12).getTime();

class Video {
  constructor() { this.listeners = new Map(); this.style = {}; this.message = { style: {} }; this.parentElement = { querySelector: () => this.message }; this.loaded = []; this.currentTime = 0; this.duration = NaN; this.paused = true; this.ended = false; }
  addEventListener(name, fn) { if (!this.listeners.has(name)) this.listeners.set(name, new Set()); this.listeners.get(name).add(fn); }
  removeEventListener(name, fn) { this.listeners.get(name)?.delete(fn); }
  emit(name) { [...(this.listeners.get(name) || [])].forEach(fn => fn()); }
  set src(value) { this.loaded.push(value); this.source = value; this.ended = false; this.currentTime = 0; }
  removeAttribute() { this.source = null; }
  pause() { this.paused = true; }
  play() { this.paused = false; return Promise.resolve(); }
}

// tracks: camera -> [[from, to, name, real length], ...] in seconds.
function harness(tracks, extra = {}) {
  const timers = new Map(), errors = [], cameras = Object.keys(tracks), videos = cameras.map(() => new Video()), lengths = {};
  let id = 0;
  const c = vm.createContext({ console, videos, ...extra, document: { readyState: 'loading', addEventListener() {}, getElementById() { return null; } }, showError: message => errors.push(message),
    setTimeout(fn, delay) { timers.set(++id, fn); return id; }, clearTimeout(key) { timers.delete(key); } });
  vm.runInContext(source, c, { filename: 'playback.js' });
  const run = code => vm.runInContext(code, c);
  const iso = seconds => new Date(START + seconds * 1000).toISOString();
  c.list = []; c.cams = cameras.map(name => ({ id: name, name }));
  const add = (camera, [from, to, name, length]) => { lengths[name] = length ?? to - from; const item = { camera_id: camera, start_time: iso(from), end_time: iso(to), file_path: name }; c.list.push(item); return item; };
  cameras.forEach(camera => tracks[camera].forEach(track => add(camera, track)));
  run('currentDate=new Date(2026,10,10);allCameras=cams;selectedCameras=cams.map(x=>x.id);videoPlayers=videos;timelineSegments=list;');
  function settle() {
    for (let i = 0; i < 20; i++) {
      for (const [key, fn] of [...timers]) if (timers.delete(key)) fn();
      videos.forEach(video => { if (video.source && video.source !== video.ready) { video.ready = video.source; video.duration = lengths[video.source]; video.emit('loadedmetadata'); } if (!video.source) video.ready = null; });
    }
  }
  // Plays in steps of a quarter of a second, as the browser's own timeupdate does.
  function play(seconds, stalled = []) {
    for (let t = 0; t < seconds; t += 0.25) {
      videos.forEach((video, index) => {
        if (!video.source || video.paused || video.ended || stalled.includes(index)) return;
        video.currentTime = Math.min(video.duration, video.currentTime + 0.25);
        video.emit('timeupdate');
        if (video.currentTime >= video.duration) { video.ended = true; video.paused = true; video.emit('ended'); }
      });
      settle();
    }
  }
  const seek = seconds => { c.seekToTime(new Date(START + seconds * 1000)); settle(); };
  const position = () => (run('currentTimePosition') - START) / 1000;
  const at = index => (Date.parse(c.list.find(item => item.file_path === videos[index].source).start_time) - START) / 1000 + videos[index].currentTime;
  return { c, run, videos, errors, seek, play, settle, position, at, add, lengths };
}
const near = (actual, wanted, slack, what) => assert.ok(Math.abs(actual - wanted) <= slack, `${what}: ${actual}, want ${wanted}`);

// Files that end at different moments: every camera plays every file, and nobody is interrupted by the others.
{
  const h = harness({ a: [[0, 60, 'a1'], [60, 120, 'a2'], [120, 180, 'a3']], b: [[-25, 35, 'b1'], [35, 95, 'b2'], [95, 155, 'b3']] });
  h.seek(5);
  assert.equal(h.position(), 5);
  h.play(140);
  assert.deepEqual(h.videos[0].loaded, ['a1', 'a2', 'a3']);
  assert.deepEqual(h.videos[1].loaded, ['b1', 'b2', 'b3']);
  near(h.at(0), 145, 1, 'camera a'); near(h.at(1), h.at(0), 1, 'the cameras stay together'); near(h.position(), 145, 1, 'the timeline position');
  assert.deepEqual(h.errors, []);
  assert.equal(h.run('playbackSessions.size'), 2); assert.equal(h.run('segmentCleanups.length'), 4); assert.equal(h.run('mediaCleanups.length'), 0);
}
// A camera that fell behind takes the position of the others at its next file.
{
  const h = harness({ a: [[0, 200, 'a1']], b: [[0, 60, 'b1'], [60, 200, 'b2']] });
  h.seek(5); h.play(10, [1]);
  near(h.at(0) - h.at(1), 10, 0.5, 'the delay before');
  h.play(60);
  assert.deepEqual(h.videos[1].loaded, ['b1', 'b2']);
  near(h.at(1), h.at(0), 1, 'the delay after');
}
// Names in whole seconds overlap by one: the next file still starts at its first frame.
{
  const h = harness({ a: [[0, 200, 'a1']], b: [[0, 61, 'b1', 60], [60, 121, 'b2', 60]] });
  h.seek(55); h.play(4.75);
  h.play(0.25);
  assert.equal(h.videos[1].source, 'b2'); assert.equal(h.videos[1].currentTime, 0);
}
// A camera without footage shows the message, and joins when the others reach its next file.
{
  const h = harness({ a: [[0, 300, 'a1']], b: [[0, 30, 'b1'], [100, 200, 'b2']], c: [[150, 300, 'c1']] });
  h.seek(5); assert.equal(h.videos[2].message.style.display, 'block');
  h.play(40);
  assert.equal(h.videos[1].style.display, 'none'); assert.equal(h.videos[1].message.style.display, 'block');
  assert.equal(h.run('isPlaying'), true);
  h.play(120);
  assert.deepEqual(h.videos[1].loaded, ['b1', 'b2']); assert.deepEqual(h.videos[2].loaded, ['c1']);
  assert.equal(h.videos[2].style.display, 'block'); assert.equal(h.videos[2].message.style.display, 'none');
  near(h.at(1), h.at(0), 1, 'camera b'); near(h.at(2), h.at(0), 1, 'camera c');
  assert.deepEqual(h.errors, []);
}
// Overlapping event clips continue at the position reached, without showing the overlap twice.
{
  const h = harness({ a: [[0, 60, 'a1'], [40, 100, 'a2']], b: [[0, 20, 'b1']] });
  h.seek(5); h.play(56);
  assert.deepEqual(h.videos[0].loaded, ['a1', 'a2']); near(h.at(0), 61, 1, 'after the overlap');
}
// All cameras end together: a gap of up to five seconds is skipped, a longer one stops playback with one message.
for (const [next, plays] of [[64, true], [70, false]]) {
  const h = harness({ a: [[0, 60, 'a1'], [next, 120, 'a2']], b: [[0, 60, 'b1'], [next + 1, 120, 'b2']] });
  h.seek(50); h.play(20);
  assert.equal(h.run('isPlaying'), plays); assert.equal(h.errors.length, plays ? 0 : 1);
  assert.equal(h.videos[0].loaded.length, plays ? 2 : 1); assert.equal(h.videos[1].loaded.length, plays ? 2 : 1);
  if (!plays) { assert.equal(h.position(), 60); assert.equal(h.run('playbackSessions.size'), 0); }
}
// Pausing holds every camera, also one that is loading, and playing goes on from there.
{
  const h = harness({ a: [[0, 60, 'a1'], [60, 120, 'a2']], b: [[0, 60, 'b1'], [60, 120, 'b2']] });
  h.seek(50); h.c.togglePlayPause(); h.play(30);
  assert.equal(h.position(), 50);
  h.videos.forEach(video => { video.currentTime = 60; video.ended = true; video.emit('ended'); }); h.settle();
  assert.equal(h.videos[0].loaded.length, 1);
  h.c.togglePlayPause(); h.settle(); h.play(5);
  assert.deepEqual(h.videos.map(video => video.source), ['a2', 'b2']); near(h.at(0), 65, 1, 'after the pause');
}
// A new seek discards everything the old position had started.
{
  const h = harness({ a: [[0, 60, 'a1'], [60, 120, 'a2']], b: [[0, 100, 'b1']] });
  h.seek(50); h.play(9.75); h.c.seekToTime(new Date(START + 10000)); h.play(1);
  near(h.position(), 11, 1, 'the new position'); assert.deepEqual(h.videos[0].loaded, ['a1', 'a1']);
}
// The day ends for all cameras at once.
{
  const day = (new Date(2026, 10, 11).getTime() - START) / 1000;
  const h = harness({ a: [[day - 60, day + 60, 'a1']], b: [[day - 90, day, 'b1'], [day, day + 90, 'b2']] });
  h.seek(day - 5); h.play(10);
  assert.equal(h.run('isPlaying'), false); assert.equal(h.position(), day - 0.001); assert.deepEqual(h.videos[1].loaded, ['b1']); assert.equal(h.errors.length, 1);
}
// A media error in a finished recording still stops playback, as with one camera.
{
  const h = harness({ a: [[0, 60, 'a1']], b: [[0, 60, 'b1']] });
  h.seek(5); h.videos[1].emit('error');
  assert.equal(h.run('isPlaying'), false); assert.equal(h.errors.length, 1);
}
// The file being written: its snapshot is lost when the file is closed. That camera waits for the published recording
// and joins there; the other one is not touched. A growing file is entered only when it reaches past the position.
{
  const h = harness({ a: [[0, 300, 'a1']], b: [[0, 70, '/open/1', 65]] });
  const open = h.c.list[1]; Object.assign(open, { in_progress: true, open_id: '1', open_duration_ms: 65000 });
  h.seek(50); h.play(5); h.videos[1].emit('error'); h.play(3);
  assert.equal(h.run('isPlaying'), true); assert.deepEqual(h.videos[1].loaded, ['/open/1']); assert.deepEqual(h.videos[0].loaded, ['a1']);
  open.closing = true;
  h.add('b', [0, 71, 'b1', 70]); h.play(3);
  assert.deepEqual(h.videos[1].loaded, ['/open/1', 'b1']); near(h.at(1), h.at(0), 1, 'in the published recording');
  h.c.list.splice(h.c.list.indexOf(open), 1);
  const next = h.add('b', [70, 90, '/open/2', 12]); Object.assign(next, { in_progress: true, open_id: '2', open_duration_ms: 2000 });
  h.play(10); assert.equal(h.videos[1].loaded.length, 2);
  next.open_duration_ms = 12000; h.play(1);
  assert.equal(h.videos[1].source, '/open/2'); near(h.at(1), h.at(0), 1.6, 'in the next growing file');
  assert.deepEqual(h.errors, []);
}
// A growing file that has not reached its position yet is being loaded: a camera without recordings does not stop it.
{
  const h = harness({ a: [[0, 70, '/open/1', 65]], b: [] });
  Object.assign(h.c.list[0], { in_progress: true, open_id: '1', open_duration_ms: 65000 });
  h.c.openRecDefer = (video, session) => { session.deferred = true; return true; };
  h.lengths['/open/1'] = 3; h.seek(50);
  const session = h.run('playbackSessions.get(videoPlayers[0])');
  assert.equal(session.deferred, true);
  for (let i = 0; i < 20; i++) { h.c.continuePlaybackCells(); h.settle(); }
  assert.equal(h.run('isPlaying'), true); assert.deepEqual(h.errors, []); assert.deepEqual(h.videos[0].loaded, ['/open/1']);
  h.videos[0].duration = 65; h.videos[0].currentTime = 50; session.deferred = false; h.c.playSession(session); h.play(5);
  near(h.position(), 55, 1, 'after the wait'); assert.deepEqual(h.errors, []);
}
// Nothing else to play while the closed file is not listed yet: playback waits, and then goes on.
{
  const h = harness({ a: [[0, 60, '/open/1', 60]], b: [] });
  const open = h.c.list[0]; Object.assign(open, { in_progress: true, open_id: '1', open_duration_ms: 60000, closing: true });
  h.seek(50); h.play(15);
  assert.equal(h.run('isPlaying'), true); assert.deepEqual(h.errors, []);
  h.c.list.splice(0, 1); h.add('a', [0, 61, 'a1', 60.5]); h.add('a', [60, 120, 'a2']);
  h.c.continuePlaybackCells(); h.settle(); h.play(5);
  assert.equal(h.videos[0].source, 'a2');
}
{
  let parses = 0;
  class CountDate extends Date { static parse(value) { parses++; return Date.parse(value); } }
  const h = harness({ a: [], b: [], c: [], d: [], e: [] }, { Date: CountDate });
  for (let i = 0; i < 7200; i++) h.add('abcde'[i % 5], [i, i + 2, 'file' + i]);
  const next = (id, time) => h.c.nextCellSegment(id, null, START + time, START + time);
  for (let i = 0; i < 4; i++) for (const id of 'abcde') assert.equal(next(id, 8000000), null);
  assert.ok(parses <= 14420, 'idle cell parses: ' + parses);
  vm.runInContext(fs.readFileSync('web/static/js/timeline-refresh.js', 'utf8'), h.c);
  h.c.renderTimeline = () => {};
  h.c.mergeRefreshedTimelineSegments(h.c.list.map((item, i) => i ? item : { ...item, file_path: 'replacement' }));
  assert.equal(next('a', 0).file_path, 'replacement');
  vm.runInContext(fs.readFileSync('web/static/js/playback-open-recording.js', 'utf8'), h.c);
  const grow = fragments => h.c.openRecApply([['a', { available: true, id: 'live', started_at: new Date(START + 8000000).toISOString(), fragments, duration_ms: fragments * 5000 }]]);
  grow(1); assert.equal(next('a', 8011000), null);
  grow(4); assert.equal(next('a', 8011000).open_fragments, 4);
}
console.log('Multi-camera continuation regressions passed');
