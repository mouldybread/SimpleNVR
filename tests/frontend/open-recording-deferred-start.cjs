'use strict';
const assert = require('node:assert/strict'), fs = require('node:fs'), vm = require('node:vm');

// Firefox reports only the part of an open snapshot it has read when the metadata is ready. When the position the seek
// wanted lies beyond that part, the page enters the file at the end of it (so the video does not end at once) and used
// to play there until the open recording script moved on: half a second of footage ten or more seconds before the
// wanted time. Now the video stays hidden and paused until the script has moved it and the seek has finished, or has
// given up waiting.
const STARTED = '2026-11-10T12:00:00.000Z', base = Date.parse(STARTED);
const SNAPSHOT = '/api/recordings/open/id_open1/snapshot.mp4?frags=25';

class Video {
  constructor() { this.listeners = {}; this.attrs = {}; this.style = { display: 'none' }; this.paused = true; this.seeking = false; this.ended = false; this.duration = NaN; this.currentTime = 0; this.playbackRate = 1; this.playCalls = 0; this.parentElement = null; }
  getAttribute(name) { return this.attrs[name] === undefined ? null : this.attrs[name]; }
  removeAttribute(name) { delete this.attrs[name]; }
  set src(value) { this.attrs.src = String(value); }
  get src() { return this.attrs.src || ''; }
  pause() { this.paused = true; }
  play() { this.playCalls++; this.paused = false; return Promise.resolve(); }
  addEventListener(name, fn) { (this.listeners[name] = this.listeners[name] || []).push(fn); }
  removeEventListener(name, fn) { this.listeners[name] = (this.listeners[name] || []).filter(item => item !== fn); }
  emit(name) { [...(this.listeners[name] || [])].forEach(fn => fn({})); }
}

function harness({ inProgress = true, playing = true } = {}) {
  const timers = new Map(); let timerID = 0;
  const context = vm.createContext({
    console, Promise, AbortController, Date, Math, Number, TIMELINE_JOIN_GAP_MS: 5000,
    document: { readyState: 'complete', visibilityState: 'visible', addEventListener() {}, getElementById: () => null },
    setTimeout(fn, delay) { const id = ++timerID; timers.set(id, { fn, delay }); return id; }, clearTimeout(id) { timers.delete(id); }, setInterval() { return 0; },
    fetch: () => Promise.resolve({ ok: false }), renderTimeline() {}, playbackError() {}, togglePlayPause() {}
  });
  for (const file of ['web/static/js/playback-state.js', 'web/static/js/playback-seek-session.js', 'web/static/js/timeline-refresh.js', 'web/static/js/playback-open-recording.js']) vm.runInContext(fs.readFileSync(file, 'utf8'), context, { filename: file });
  const run = code => vm.runInContext(code, context);
  run('allCameras = [{id:"a",name:"Front"}]; selectedCameras = ["a"]; currentDate = new Date();');
  const segment = inProgress
    ? { camera_id: 'a', camera_name: 'Front', start_time: STARTED, end_time: new Date().toISOString(), file_path: SNAPSHOT, size: 0, in_progress: true, open_id: 'id_open1', open_fragments: 25, open_duration_ms: 50000 }
    : { camera_id: 'a', camera_name: 'Front', start_time: STARTED, end_time: new Date(base + 60000).toISOString(), file_path: '/recordings/a/20261110/x.mp4', size: 1 };
  run('timelineSegments.push(' + JSON.stringify(segment) + ')');
  run('openRecList = timelineSegments; openRecLastState = Date.now() + 1e9; openRecLastEnd = Date.now() + 1e9');
  const video = new Video();
  context.__video = video;
  run('videoPlayers = [__video]; isPlaying = ' + playing);
  const flush = () => { for (let i = 0; i < 10 && timers.size; i++) for (const [id, timer] of [...timers]) { timers.delete(id); timer.fn(); } };
  // The page seeks to 15 s into the file and the browser reports the metadata with the given duration.
  const seek = (seconds, duration) => {
    context.performSeek(new Date(base + seconds * 1000), run('seekGeneration'));
    flush();
    video.duration = duration;
    video.emit('loadedmetadata');
  };
  return { run, video, seek, flush, tick: () => context.openRecTick(), session: () => { context.__s = run('playbackSessions.get(__video)'); return context.__s; } };
}

{
  // Partial duration: hidden and paused at the end of the part read, then moved to the wanted position, and shown playing
  // once the seek has finished.
  const h = harness();
  h.seek(15, 3.3);
  assert.equal(h.video.currentTime, 2.8, 'entered half a second before the end of the part read');
  assert.equal(h.video.style.visibility, 'hidden');
  assert.equal(h.video.playCalls, 0, 'not playing');
  h.tick();
  assert.equal(h.video.style.visibility, 'hidden', 'still waiting while the duration is partial');
  assert.equal(h.video.playCalls, 0);
  h.video.duration = 14;
  h.tick();
  assert.equal(h.video.style.visibility, 'hidden', 'the duration does not reach the wanted position yet');
  h.video.duration = 50;
  h.tick();
  assert.equal(h.video.currentTime, 15);
  assert.equal(h.video.style.visibility, 'hidden', 'stays hidden until the seek has finished');
  assert.equal(h.video.playCalls, 0);
  h.tick();
  assert.equal(h.video.playCalls, 0, 'still waiting for the seek');
  h.video.emit('seeked');
  assert.equal(h.video.style.visibility, '');
  assert.equal(h.video.playCalls, 1);
  h.video.emit('seeked');
  h.tick();
  assert.equal(h.video.playCalls, 1, 'started once');
}

{
  // The seek never reports its end: after the wait the video is shown and played anyway.
  const h = harness();
  h.seek(15, 3.3);
  h.video.duration = 50;
  h.tick();
  assert.equal(h.video.currentTime, 15);
  assert.equal(h.video.style.visibility, 'hidden');
  h.flush();
  assert.equal(h.video.style.visibility, '');
  assert.equal(h.video.playCalls, 1);
}

{
  // After a few seconds the wait ends where the position is, and the video is shown and played.
  const h = harness();
  h.seek(15, 3.3);
  h.run('openRecSeenAt.set(playbackSessions.get(__video), Date.now() - 1000)');
  h.tick();
  assert.equal(h.video.style.visibility, 'hidden');
  h.run('openRecSeenAt.set(playbackSessions.get(__video), Date.now() - 6000)');
  h.tick();
  assert.equal(h.video.currentTime, 2.8);
  assert.equal(h.video.style.visibility, '');
  assert.equal(h.video.playCalls, 1);
}

{
  // The duration is complete at once (Chrome), or the segment is a published recording: nothing is hidden, play starts at once.
  const h = harness();
  h.seek(15, 50);
  assert.equal(h.video.currentTime, 15);
  assert.notEqual(h.video.style.visibility, 'hidden');
  assert.equal(h.video.playCalls, 1);
  const g = harness({ inProgress: false });
  g.seek(15, 3.3);
  assert.notEqual(g.video.style.visibility, 'hidden');
  assert.equal(g.video.playCalls, 1);
}

{
  // The viewer paused meanwhile: the video is shown again, once the seek has finished, but not started.
  const h = harness();
  h.seek(15, 3.3);
  h.run('isPlaying = false');
  h.video.duration = 50;
  h.tick();
  assert.equal(h.video.currentTime, 15);
  h.video.emit('seeked');
  assert.equal(h.video.style.visibility, '');
  assert.equal(h.video.playCalls, 0);
}

{
  // A new seek while waiting shows the element again before it loads the next file.
  const h = harness();
  h.seek(15, 3.3);
  assert.equal(h.video.style.visibility, 'hidden');
  h.run('seekGeneration++; performSeek(new Date(' + (base + 20000) + '), seekGeneration)');
  h.flush();
  assert.equal(h.video.style.visibility, '', 'hidden state does not outlive the seek that caused it');
}

// Absolute heads at 100 and 102 seconds, not file offsets. The third camera has no footage.
function group(publishedStart = null) {
  const h = harness(), b = new Video();
  h.run(`currentDate = new Date(${base}); timelineSegments = [];
    allCameras = ['a','b','c'].map(id => ({id})); selectedCameras = ['a','b','c'];
    openRecUseList([['a',{available:true,id:'first',started_at:'${STARTED}',duration_ms:100000,fragments:50}],
      ['b',{available:true,id:'second',started_at:new Date(${base + 12000}).toISOString(),duration_ms:90000,fragments:45}]])`);
  if (publishedStart !== null) h.run(`timelineSegments[1] = {camera_id:'b',file_path:'/recordings/b.mp4',
    start_time:new Date(${base + publishedStart * 1000}).toISOString(),end_time:new Date(${base + 110000}).toISOString()};
    openRecEntries.delete('b')`);
  h.run('videoPlayers').push(b, new Video());
  h.run(`seekToTime(new Date(${base + 97000}))`);
  h.flush();
  h.video.duration = 100;
  h.video.emit('loadedmetadata');
  h.ready = duration => { b.duration = duration; b.emit('loadedmetadata'); };
  return { ...h, b };
}

for (const duration of [Infinity, 20, 78.3, 90]) {
  const h = group();
  assert.equal(h.run('currentTimePosition'), base + 90000);
  assert.equal(h.video.currentTime, 90);
  assert.equal(h.run('videoPlayers[2].style.display'), 'none');
  h.tick();
  h.video.currentTime = 91.25;
  h.ready(duration);
  h.tick();
  if (duration !== 90) {
    assert.equal(h.b.style.visibility, 'hidden');
    assert.equal(h.b.playCalls, 0);
    h.video.currentTime = 92.5;
    h.b.duration = 90;
    h.tick();
    assert.equal(h.b.style.visibility, 'hidden');
    h.b.emit('seeked');
  }
  assert.equal(h.b.currentTime + 12, h.video.currentTime);
  assert.equal(h.b.playCalls, 1);
  assert.equal(h.video.playCalls, 1);
}
{
  // The browser knew the duration immediately, but did not decode until the next second.
  const h = group();
  h.b.readyState = 1;
  h.ready(90);
  h.tick();
  h.video.currentTime = 91.4;
  h.b.readyState = 3;
  h.tick();
  assert.equal(h.b.currentTime + 12, 91.4);
  h.video.currentTime = 93;
  h.tick();
  assert.equal(h.b.currentTime + 12, 91.4, 'adoption does not become continuous correction');
}
for (const cancel of [true, false]) {
  const h = group();
  h.ready(Infinity);
  h.video.currentTime = 92;
  h.b.duration = 90;
  h.tick();
  h.run(cancel ? 'cancelPlaybackTasks()' : 'isPlaying = false');
  h.b.emit('seeked');
  h.flush();
  assert.equal(h.b.playCalls, 0);
  assert.equal(h.b.style.visibility, cancel ? 'hidden' : '');
}
for (const start of [12, 94]) {
  const h = group(start);
  h.ready(110 - start);
  h.tick();
  assert.equal(h.video.currentTime, Math.max(90, start), 'stay inside shared coverage');
  assert.equal(h.b.currentTime + start, h.video.currentTime);
}

console.log('Open recording deferred start regressions passed in ' + process.env.TZ);
