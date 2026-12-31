'use strict';
const assert = require('node:assert/strict'), fs = require('node:fs'), vm = require('node:vm');

// A browser may report only the part of an open snapshot it has read when the metadata is ready (Firefox: the first
// megabyte, 6 s of a 50 s snapshot). The seek has entered the file before the end of that part; the open recording
// script moves on to the position the seek wanted once the duration has grown, and gives up after a few seconds.
// The same file covers the Play button after playback ran dry inside the open block.
const STARTED = '2026-11-10T12:00:00.000Z', base = Date.parse(STARTED);
const SNAPSHOT = '/api/recordings/open/id_open1/snapshot.mp4?frags=25';

class Video {
  constructor() { this.listeners = {}; this.attrs = { src: SNAPSHOT }; this.style = { display: 'block' }; this.paused = false; this.seeking = false; this.ended = false; this.duration = 6; this.currentTime = 5.5; this.playbackRate = 1; }
  getAttribute(name) { return this.attrs[name] === undefined ? null : this.attrs[name]; }
  addEventListener(name, fn) { (this.listeners[name] = this.listeners[name] || []).push(fn); }
  removeEventListener(name, fn) { this.listeners[name] = (this.listeners[name] || []).filter(item => item !== fn); }
}

function harness(cameras = ['a']) {
  const context = vm.createContext({
    console, Promise, AbortController, Date, Math, Number,
    document: { readyState: 'complete', visibilityState: 'visible', addEventListener() {} },
    setTimeout() { return 0; }, clearTimeout() {}, setInterval() { return 0; },
    fetch: () => Promise.resolve({ ok: false }),
    performSeek() {}, togglePlayPause() {}, renderTimeline() {}
  });
  for (const file of ['web/static/js/playback-state.js', 'web/static/js/playback-seek-session.js', 'web/static/js/timeline-refresh.js', 'web/static/js/playback-open-recording.js']) vm.runInContext(fs.readFileSync(file, 'utf8'), context, { filename: file });
  const run = code => vm.runInContext(code, context);
  context.__seen = [];
  context.__perform = () => {};
  run('openRecOriginalPerformSeek = __perform');
  run('allCameras = [{id:"a",name:"Front"},{id:"b",name:"Back"}]; selectedCameras = ' + JSON.stringify(cameras) + '; currentDate = new Date();');
  run('timelineSegments.push({camera_id:"a",camera_name:"Front",start_time:"' + STARTED + '",end_time:new Date().toISOString(),file_path:"' + SNAPSHOT + '",size:0,in_progress:true,open_id:"id_open1",open_fragments:25,open_duration_ms:50000})');
  run('openRecList = timelineSegments; openRecLastState = Date.now() + 1e9; openRecLastEnd = Date.now() + 1e9');
  const video = new Video();
  context.__video = video;
  run('videoPlayers = [__video]; isPlaying = true');
  const session = () => run('playbackSessions.get(__video)');
  const start = (seconds, generation) => {
    if (seconds !== null) context.performSeek(new Date(base + seconds * 1000), generation);
    context.attachPlaybackSession(video, 0, run('seekGeneration'));
  };
  const tick = () => context.openRecTick();
  const adopted = () => { context.__session = session(); return run('openRecAdopted.get(__video) === __session'); };
  return { context, run, video, start, tick, adopted, session };
}

async function main() {
  // The duration is partial at first: the position stays where the page entered the file, then moves to the wanted one.
  {
    const h = harness();
    h.start(26, 0);
    h.tick();
    assert.equal(h.video.currentTime, 5.5, 'nothing moves while the duration is partial');
    assert.equal(h.adopted(), false);
    h.video.duration = 20;
    h.tick();
    assert.equal(h.video.currentTime, 5.5, 'the duration does not reach the wanted position yet');
    h.video.duration = 50;
    h.tick();
    assert.equal(h.video.currentTime, 26);
    assert.equal(h.adopted(), true);
    h.video.currentTime = 30;
    h.tick();
    assert.equal(h.video.currentTime, 30, 'moved once only');
  }

  // After a few seconds the position is left where it is, whatever the duration does later.
  {
    const h = harness();
    h.start(26, 0);
    h.tick();
    h.context.__session = h.session();
    h.run('openRecSeenAt.set(__session, Date.now() - 6000)');
    h.tick();
    assert.equal(h.video.currentTime, 5.5);
    assert.equal(h.adopted(), true);
    h.video.duration = 50;
    h.tick();
    assert.equal(h.video.currentTime, 5.5);
  }

  // The duration is complete at once (Chrome): a position that is already right is not touched, a wrong one is moved.
  {
    const h = harness();
    h.start(26, 0);
    h.video.duration = 50; h.video.currentTime = 26.2;
    h.tick();
    assert.equal(h.video.currentTime, 26.2);
    assert.equal(h.adopted(), true);
    const g = harness();
    g.start(26, 0);
    g.video.duration = 50; g.video.currentTime = 6;
    g.tick();
    assert.equal(g.video.currentTime, 26);
  }

  // A snapshot refresh between seek and adoption must not move the shared target.
  {
    const h = harness(['a', 'b']);
    h.run('timelineSegments[0].open_duration_ms = 100000; openRecEntries.set("a", timelineSegments[0])');
    h.start(98, 0);
    assert.equal(h.run('openRecWant.ms'), base + 90000);
    h.run('timelineSegments[0].open_duration_ms = 104000');
    h.video.duration = 100; h.video.currentTime = 98;
    h.tick();
    assert.equal(h.video.currentTime, 90);
  }

  // A seek of another generation, or none, leaves the old rule: the position is moved back to ten seconds before the end.
  for (const generation of [3, null]) {
    const h = harness();
    h.start(generation === null ? null : 26, generation === null ? 0 : generation);
    h.video.duration = 50; h.video.currentTime = 48;
    h.tick();
    assert.equal(h.video.currentTime, 40);
    assert.equal(h.adopted(), true);
  }

  // The seek that starts a session is the last one asked for, and its time is the lagged one.
  {
    const h = harness();
    h.run('openRecEntries.set("a", timelineSegments[0])');
    h.context.performSeek(new Date(base + 48000), 4);
    assert.equal(h.run('openRecWant.generation'), 4);
    assert.equal(h.run('openRecWant.ms'), base + 40000);
  }

  // Play after playback ran dry starts again from the selected time inside the open block. In a published recording the
  // page asks for a new selection after a media error on purpose, and with no recording at the time it asks as well; both
  // are left to the page.
  for (const [name, at, expectSeek] of [['open block', 20, true], ['published recording', -300, false], ['no recording at the time', -900, false]]) {
    const h = harness();
    const calls = [], original = [];
    h.context.seekToTime = time => { calls.push(time.getTime()); return true; };
    h.context.__toggle = () => { original.push(1); };
    h.run('openRecOriginalToggle = __toggle');
    h.run('timelineSegments.push({camera_id:"a",start_time:"' + new Date(base - 600000).toISOString() + '",end_time:"' + new Date(base - 120000).toISOString() + '",file_path:"/recordings/a/20261110/old.mp4",size:1})');
    h.run('isPlaying = false; videoPlayers = []; currentTimePosition = ' + (base + at * 1000));
    h.context.togglePlayPause();
    assert.equal(calls.length, expectSeek ? 1 : 0, name);
    assert.equal(original.length, expectSeek ? 0 : 1, name);
    if (expectSeek) assert.equal(calls[0], base + at * 1000, name);
  }

  console.log('Open recording partial duration regressions passed in ' + process.env.TZ);
}

main().catch(error => { console.error(error); process.exit(1); });
