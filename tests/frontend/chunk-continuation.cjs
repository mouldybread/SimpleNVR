'use strict';
const assert = require('node:assert/strict'), fs = require('node:fs'), vm = require('node:vm');

// Continuing from one chunk to the next (issue 53). The stamped end of a chunk is rounded up to the next second,
// so it overlaps the next chunk by one second although the files meet exactly. Playback must continue at the start
// of the next chunk, from its first frame, and must play that chunk and not the one that has just ended.
const file = 'web/static/js/playback-seek-session.js';
const START = Date.parse('2026-11-10T07:32:45.000Z');
const iso = seconds => new Date(START + seconds * 1000).toISOString();
const chunk = (name, from, to) => ({ camera_id: 'a', start_time: iso(from), end_time: iso(to), file_path: '/recordings/a/20261110/' + name + '.mp4' });

class Video {
  constructor() { this.listeners = {}; this.attrs = {}; this.style = { display: '' }; this.paused = true; this.ended = false; this.currentTime = 0; this.duration = 60; this.parentElement = { querySelector: () => null }; }
  addEventListener(name, fn) { (this.listeners[name] = this.listeners[name] || []).push(fn); }
  removeEventListener(name, fn) { this.listeners[name] = (this.listeners[name] || []).filter(item => item !== fn); }
  emit(name) { [...(this.listeners[name] || [])].forEach(fn => fn({})); }
  pause() { this.paused = true; }
  play() { this.paused = false; return Promise.resolve(); }
  removeAttribute(name) { delete this.attrs[name]; }
  set src(value) { this.attrs.src = value; }
  get src() { return this.attrs.src; }
}

function harness(segments) {
  const timers = new Map();
  let nextTimer = 0;
  const context = vm.createContext({
    console, Promise, Date, Math, Number,
    setTimeout(fn, delay) { const id = ++nextTimer; timers.set(id, { fn, delay }); return id; },
    clearTimeout(id) { timers.delete(id); },
    document: { getElementById: () => null }
  });
  vm.runInContext(`
    var pendingEventNavigation=null,isUpdatingGrid=false,pendingSeekTime=null,lastSeekTime=null,seekGeneration=0,seekTimeoutId=null;
    var pendingVideoTimeouts=[],mediaCleanups=[],segmentCleanups=[],playbackSessions=new Map(),playbackIntentVersion=0,playbackSpeed=1;
    var isPlaying=true,currentTimePosition=null,videoPlayers=[],selectedCameras=['a'],timelineSegments=[],currentDate=new Date(${START});
    var TIMELINE_JOIN_GAP_MS=5000;
    function cancelPlaybackTasks(){seekGeneration++;pendingVideoTimeouts.forEach(clearTimeout);pendingVideoTimeouts=[];}
    function playbackError(message){errors.push(message);}
    function playbackHint(message){errors.push(message);}
    function renderTimeline(){}
    function getOrderedSelectedCameras(){return selectedCameras;}
    function localDateKey(date){return date.toISOString().slice(0,10);}
    function timelineWindowForDay(day){return {start_time:day+'T00:00:00.000Z',end_time:day+'T23:59:59.999Z'};}
    var errors=[];
  `, context);
  vm.runInContext(fs.readFileSync(file, 'utf8'), context, { filename: file });
  context.timelineSegmentsInput = segments;
  vm.runInContext('timelineSegments=timelineSegmentsInput', context);
  const run = code => vm.runInContext(code, context);
  const flush = () => { for (let i = 0; i < 20 && timers.size; i++) for (const [id, timer] of [...timers]) { timers.delete(id); timer.fn(); } };
  return { context, run, flush };
}

async function main() {
  // The chunk that has just ended is stamped to end at 07:33:46; the next one starts at 07:33:45.
  const first = chunk('first', 0, 61), second = chunk('second', 60, 121);

  // The real performSeek, with no chunk named, finds the chunk that has just ended: the reason for the named chunk.
  {
    const h = harness([first, second]);
    const video = new Video();
    h.context.__video = video; h.run('videoPlayers=[__video]');
    h.run('performSeek(new Date(' + (START + 60000) + '))'); h.flush();
    assert.equal(video.src, first.file_path);
  }

  // Naming the next chunk plays that chunk, from its first frame.
  {
    const h = harness([first, second]);
    const video = new Video();
    h.context.__video = video; h.run('videoPlayers=[__video]');
    h.run('performSeek(new Date(' + (START + 60000) + '),seekGeneration,"' + second.file_path + '")'); h.flush();
    assert.equal(video.src, second.file_path);
    video.duration = 60; video.emit('loadedmetadata');
    assert.equal(video.currentTime, 0);
    // A named chunk that does not contain the time is ignored.
    const other = harness([first, second]);
    const v2 = new Video();
    other.context.__video = v2; other.run('videoPlayers=[__video]');
    other.run('performSeek(new Date(' + (START + 30000) + '),seekGeneration,"' + second.file_path + '")'); other.flush();
    assert.equal(v2.src, first.file_path);
  }

  // At the end of a chunk, playback continues at the start of the next one, and the log message stays quiet.
  for (const [name, segments, resumeAt] of [
    ['the stamped end overlaps the next chunk', [first, second], 60],
    ['the chunks meet', [chunk('first', 0, 60), second], 60],
    ['a gap of a keyframe', [chunk('first', 0, 60), chunk('second', 62, 122)], 62]
  ]) {
    const h = harness(segments);
    const video = new Video();
    h.context.__video = video; h.context.__segment = segments[0];
    h.run('videoPlayers=[__video]; var session=attachPlaybackSession(__video,0,seekGeneration); attachPlaybackContinuation(__video,0,__segment,seekGeneration);');
    const calls = [];
    h.context.performSeek = (time, generation, preferred) => calls.push([time.getTime(), generation, preferred]);
    video.ended = true; video.emit('ended');
    assert.equal(calls.length, 1, name);
    assert.equal(calls[0][0], START + resumeAt * 1000, name);
    assert.equal(calls[0][2], segments[1].file_path, name);
    assert.equal(h.run('currentTimePosition'), START + resumeAt * 1000, name);
    assert.equal(JSON.stringify(h.run('errors')), '[]', name);
  }

  // More than one candidate, none, or a chunk too far away still stops with the existing message.
  for (const [name, segments] of [
    ['two candidates', [first, chunk('b1', 60, 121), chunk('b2', 61, 122)]],
    ['no later chunk', [first]],
    ['a gap that is too long', [first, chunk('late', 70, 130)]]
  ]) {
    const h = harness(segments);
    const video = new Video();
    h.context.__video = video; h.context.__segment = first;
    h.run('videoPlayers=[__video]; attachPlaybackSession(__video,0,seekGeneration); attachPlaybackContinuation(__video,0,__segment,seekGeneration);');
    const calls = [];
    h.context.performSeek = () => calls.push(1);
    video.ended = true; video.emit('ended');
    assert.equal(calls.length, 0, name);
    assert.equal(JSON.stringify(h.run('errors')), JSON.stringify(['No unique contiguous recording; select another time to continue']), name);
  }

  // A growing file: a browser may report only the part it has read when the metadata is ready. A position beyond that
  // part is entered half a second before its end, so the video does not end at once. A finished file keeps the old clamp.
  for (const [name, inProgress, expected] of [['growing', true, 5.5], ['finished', false, 6]]) {
    const open = { camera_id: 'a', start_time: iso(0), end_time: iso(100), file_path: '/recordings/a/20261110/open.mp4', in_progress: inProgress };
    const h = harness([open]);
    const video = new Video();
    h.context.__video = video; h.run('videoPlayers=[__video]');
    h.run('performSeek(new Date(' + (START + 26000) + '))'); h.flush();
    video.duration = 6; video.emit('loadedmetadata');
    assert.equal(video.currentTime, expected, name);
    video.currentTime = 0;
    const early = harness([open]);
    const v2 = new Video();
    early.context.__video = v2; early.run('videoPlayers=[__video]');
    early.run('performSeek(new Date(' + (START + 3000) + '))'); early.flush();
    v2.duration = 6; v2.emit('loadedmetadata');
    assert.equal(v2.currentTime, 3, name + ' within the part that is known');
  }

  console.log('Chunk continuation regressions passed in ' + process.env.TZ);
}

main().catch(error => { console.error(error); process.exit(1); });
