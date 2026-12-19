'use strict';
const assert = require('node:assert/strict'), fs = require('node:fs'), vm = require('node:vm');

// Clicks and continuation around the rotation of an open file (issue 53): a click on a running block when the page has not
// heard from the server for a moment asks for the state first, so a file that was rotated meanwhile is held instead of
// answered with a 404; the hand-off to the published recording continues from where the old snapshot got to; and the
// "no recording follows" message is held back while the hand-off is pending.
const STARTED = '2026-11-10T12:00:00.000Z', base = Date.parse(STARTED);
const settle = () => new Promise(resolve => setImmediate(resolve));
const reply = (status, body = {}) => ({ status, ok: status >= 200 && status < 300, headers: { get: () => null }, json: async () => JSON.parse(JSON.stringify(body)) });
const open = (id, fragments, extra = {}) => ({ available: true, id, generation: 7, fragments, duration_ms: fragments * 2000, snapshot_bytes: 1000, started_at: STARTED, ...extra });

function harness() {
  const timers = new Map(); let timerID = 0;
  const state = { answer: () => reply(200, { available: false }) };
  const calls = [], seeks = [];
  const context = vm.createContext({
    console, Promise, AbortController, Date, Math, Number,
    document: { readyState: 'complete', visibilityState: 'visible', addEventListener() {}, getElementById: () => null },
    setTimeout(fn, delay) { const id = ++timerID; timers.set(id, { fn, delay }); return id; }, clearTimeout(id) { timers.delete(id); }, setInterval() { return 0; },
    fetch(url) { calls.push(url); return Promise.resolve().then(() => state.answer()); },
    renderTimeline() {}, playbackError() {}, togglePlayPause() {}, performSeek() {}
  });
  for (const file of ['web/static/js/playback-state.js', 'web/static/js/playback-seek-session.js', 'web/static/js/timeline-refresh.js', 'web/static/js/playback-open-recording.js']) vm.runInContext(fs.readFileSync(file, 'utf8'), context, { filename: file });
  const run = code => vm.runInContext(code, context);
  context.__seek = time => { seeks.push(time.getTime()); return true; };
  run('openRecOriginalSeekToTime = __seek; selectedCameras = ["a"]; allCameras = [{id:"a",name:"Front"}]; currentDate = new Date();');
  return { context, run, state, calls, seeks, timers, tick: () => context.openRecTick(), fire: delay => { for (const [id, timer] of [...timers]) if (timer.delay === delay) { timers.delete(id); timer.fn(); } } };
}

async function running(h, fragments = 20) {
  h.state.answer = () => reply(200, open('id_open1', fragments));
  await h.context.openRecPollOnce();
  h.run('openRecLastState = Date.now() + 1e9; openRecList = timelineSegments');
}

async function main() {
  // A click on a running block with a stale picture of the server asks for the state first.
  {
    const h = harness();
    await running(h);
    h.run('openRecLastApplied = 0');
    const before = h.calls.length;
    assert.equal(h.context.seekToTime(new Date(base + 20000)), true);
    assert.deepEqual(h.seeks, [], 'not made before the answer');
    await settle(); await settle();
    assert.equal(h.calls.length, before + 1);
    assert.deepEqual(h.seeks, [base + 20000], 'the same file: the seek is made');
  }

  // The file was rotated meanwhile: the block is closed and the click is held until the recording is listed.
  {
    const h = harness();
    await running(h);
    h.run('openRecLastApplied = 0; lastSeekTime = 1');
    h.state.answer = () => reply(200, open('id_open2', 3));
    h.context.seekToTime(new Date(base + 20000));
    await settle(); await settle();
    assert.deepEqual(h.seeks, []);
    assert.equal(h.run('timelineSegments.filter(segment => segment.closing).length'), 1);
    assert.equal(h.run('openRecResume.time'), base + 20000);
  }

  // No answer (an error): the seek is made as it would have been.
  {
    const h = harness();
    await running(h);
    h.run('openRecLastApplied = 0');
    h.state.answer = () => reply(500);
    h.context.seekToTime(new Date(base + 20000));
    await settle(); await settle();
    assert.deepEqual(h.seeks, [base + 20000]);
  }

  // A newer seek replaces a click that is waiting for its answer.
  {
    const h = harness();
    await running(h);
    h.run('openRecLastApplied = 0');
    h.context.seekToTime(new Date(base + 20000));
    h.run('openRecLastApplied = Date.now()');
    h.context.seekToTime(new Date(base + 30000));
    await settle(); await settle();
    assert.deepEqual(h.seeks, [base + 30000]);
  }

  // A recent answer, a time outside the running block and several cameras are not checked.
  {
    const h = harness();
    await running(h);
    const before = h.calls.length;
    h.context.seekToTime(new Date(base + 20000));
    h.run('openRecLastApplied = 0');
    h.context.seekToTime(new Date(base - 60000));
    h.run('allCameras = [{id:"a",name:"Front"},{id:"b",name:"Back"}]; selectedCameras = ["a","b"]');
    h.context.seekToTime(new Date(base + 20000));
    assert.deepEqual(h.seeks, [base + 20000, base - 60000, base + 20000]);
    assert.equal(h.calls.length, before);
  }

  // The hand-off continues from where the old snapshot got to, not from where it was when the rotation was seen.
  {
    const h = harness();
    await running(h);
    const video = { currentTime: 40, paused: false, attrs: { src: '/api/recordings/open/id_open1/snapshot.mp4?frags=20' }, getAttribute(name) { return this.attrs[name] || null; } };
    h.context.__video = video;
    h.run('videoPlayers = [__video]; isPlaying = true; openRecWasPlaying.set(__video, true)');
    h.state.answer = () => reply(200, open('id_open2', 3));
    await h.context.openRecPollOnce();
    assert.equal(h.run('openRecResume.time'), base + 40000);
    video.currentTime = 41.3;
    h.run('timelineSegments.push({camera_id:"a",camera_name:"Front",start_time:"' + STARTED + '",end_time:"' + new Date(base + 60000).toISOString() + '",file_path:"/recordings/a/20261110/x.mp4",size:1})');
    h.tick();
    assert.deepEqual(h.seeks, [base + 41300]);
  }

  // The message that no recording follows the snapshot is held back while the file's closing is pending, and shown after
  // a moment if it was not closed.
  {
    const h = harness();
    await running(h);
    const segment = h.run('timelineSegments[0]');
    let gaveUp = 0;
    h.context.__segment = segment; h.context.__giveUp = () => { gaveUp++; };
    assert.equal(h.run('openRecEndedHold({in_progress:false}, __giveUp)'), false);
    segment.closing = true;
    assert.equal(h.run('openRecEndedHold(__segment, __giveUp)'), true);
    assert.ok(![...h.timers.values()].some(timer => timer.delay === 3000), 'nothing to wait for');
    segment.closing = false;
    assert.equal(h.run('openRecEndedHold(__segment, __giveUp)'), true);
    assert.equal(h.run('openRecLastState'), 0, 'the state is asked for at once');
    h.fire(3000);
    assert.equal(gaveUp, 1, 'the file was not closed: the message is shown');
    // The closing is seen before the moment is over.
    h.run('openRecEndedHold(__segment, __giveUp)');
    segment.closing = true;
    h.fire(3000);
    assert.equal(gaveUp, 1);
    // The viewer seeks elsewhere first.
    segment.closing = false;
    h.run('openRecEndedHold(__segment, __giveUp)');
    h.run('seekGeneration++');
    h.fire(3000);
    assert.equal(gaveUp, 1);
  }

  // While a video waits hidden for its growing file to reach the wanted position, the playhead stays where the click put it
  // and does not follow the position the page entered the file at.
  {
    const h = harness();
    await running(h);
    const listeners = {};
    const video = { currentTime: 5.5, duration: 6, paused: false, ended: false, style: {}, addEventListener(name, fn) { (listeners[name] = listeners[name] || []).push(fn); }, removeEventListener() {}, getAttribute() { return null; }, play() { return Promise.resolve(); }, pause() {} };
    h.context.__video = video;
    h.run('videoPlayers = [__video]; isPlaying = true; currentTimePosition = ' + (base + 26000));
    const generation = h.run('seekGeneration'), segment = h.run('timelineSegments[0]');
    const session = h.context.attachPlaybackSession(video, 0, generation);
    h.context.attachSingleCameraContinuation(video, 0, segment, generation);
    h.context.openRecDefer(video, session);
    listeners.timeupdate.forEach(fn => fn());
    assert.equal(h.run('currentTimePosition'), base + 26000, 'the playhead stays at the click');
    h.context.openRecRelease(video, session);
    video.currentTime = 26;
    listeners.timeupdate.forEach(fn => fn());
    assert.equal(h.run('currentTimePosition'), base + 26000);
    video.currentTime = 27;
    listeners.timeupdate.forEach(fn => fn());
    assert.equal(h.run('currentTimePosition'), base + 27000, 'and follows the video again once it is released');
  }

  console.log('Open recording hand-off regressions passed in ' + process.env.TZ);
}

main().catch(error => { console.error(error); process.exit(1); });
