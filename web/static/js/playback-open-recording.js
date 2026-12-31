// Playback of a recording that is still being written (issue 53, checkpoint 3).
//
// For each camera whose continuous session writes a fragmented file, the server answers
// /api/recordings/open/state?camera_id=ID and serves /api/recordings/open/ID/snapshot.mp4?frags=K, the file up to
// its K-th complete fragment as a finite MP4. This script
//   - keeps one entry per camera in timelineSegments (in_progress), from that state, so the timeline draws the
//     open block up to now and a click inside it plays the snapshot of the latest fragment it knows;
//   - starts playback at least OPEN_REC_LAG_S behind the end of a snapshot, which keeps swaps rare and the data
//     fetched near the stream's own rate (the browser spike measured 1.5 times at 10 s and 4.6 times at the edge);
//   - near the end of a snapshot, loads a newer one into a second video element and switches to it only when it
//     plays where the old one was, so the picture does not stop. A browser that cannot seek into the file yet
//     (Firefox reads it from the start) keeps the old element and plays it to its end;
//   - when the muxer closes the file (the entry's open id changes, or the session ends), a viewer who was playing it
//     is moved on to the published recording at the same moment, as soon as the timeline lists that recording.
//     From there the normal continuation runs into the next open entry;
//   - keeps the block of a file that has just been closed on the timeline until the published recording is listed,
//     so it does not vanish for the seconds the publication and the next timeline refresh take;
//   - starts a seek into the open block already 10 s behind the end of the snapshot, so playback does not begin at
//     the very end and jump back, and lets the Play button restart playback inside the open block after it ran dry;
//   - remembers where a seek wanted to start and, when a browser reported only part of the snapshot's duration when
//     its metadata was ready (Firefox), moves on to that position once the duration has grown. Until then the video
//     is kept hidden and paused, so the footage at the end of the part it has read is never shown. A browser that
//     reports no duration at all (Infinity) is treated the same way: the file is entered at 0 and the page waits for
//     a duration instead of seeking past what has been read. The video is shown again only once the move to the
//     wanted position has finished, so the first frame of the file is not shown meanwhile;
//   - draws the open block in whole units of OPEN_REC_UNIT_MS from the start of the file. The unit that holds the end of
//     the newest snapshot is the recording head: it is amber, reaches into the future and is not clickable. It does not
//     grow and does not follow the clock; it moves on by one unit when the snapshot's duration crosses a unit boundary,
//     and the unit it leaves is blue and can be played. Nothing before the head is amber, also not the block of a file
//     that has just been closed;
//   - holds a click on the block of a file that has just been closed (its snapshot is gone and its published recording
//     is not listed yet) and seeks as soon as the recording is listed.
// None of its requests renews the login session: the server serves everything under /api/recordings/open/ without
// saving the session, so a page left open still times out.
const OPEN_REC_PREFIX = '/api/recordings/open/';
const OPEN_REC_LAG_S = 10;
const OPEN_REC_NEAR_END_S = 3;
const OPEN_REC_LANDING_S = 1.5;
const OPEN_REC_STATE_MS = 2000;
const OPEN_REC_FRESH_MS = 1500;
const OPEN_REC_ENDED_GRACE_MS = 3000;
const OPEN_REC_STATE_PLAYING_MS = 1000;
const OPEN_REC_TICK_MS = 250;
const OPEN_REC_RETRY_MS = 1000;
const OPEN_REC_FETCH_TIMEOUT_MS = 8000;
const OPEN_REC_SWAP_TIMEOUT_MS = 8000;
const OPEN_REC_RESUME_MS = 60000;
const OPEN_REC_NUDGE_FIRST_MS = 500;
const OPEN_REC_NUDGE_MS = 1000;
const OPEN_REC_UNIT_MS = 10000;
const OPEN_REC_CLOSING_MS = 60000;
const OPEN_REC_MATCH_MS = 5000;
const OPEN_REC_DURATION_WAIT_MS = 5000;
const OPEN_REC_SEEKED_WAIT_MS = 1500;
let openRecEntries = new Map(), openRecList = null, openRecBusy = false, openRecTimer = null;
let openRecLastState = 0, openRecLastApplied = 0, openRecVerifyToken = 0, openRecResume = null, openRecClosing = [], openRecWant = null;
let openRecOriginalPerformSeek = performSeek, openRecOriginalToggle = togglePlayPause, openRecOriginalSeekToTime = seekToTime;
const openRecSeenAt = new WeakMap(), openRecWasPlaying = new WeakMap(), openRecAdopted = new WeakMap(), openRecSwapping = new WeakSet(), openRecNoSwap = new WeakSet(), openRecRetryAt = new WeakMap();

function openRecSnapshotPath(id, frags) {
  return OPEN_REC_PREFIX + encodeURIComponent(id) + '/snapshot.mp4' + (frags > 0 ? '?frags=' + frags : '');
}
// The end of the unit that holds the end of a snapshot of the given duration: the block is drawn up to here.
function openRecBlockEnd(startMs, durationMs) {
  const duration = durationMs > 0 ? durationMs : 0;
  return startMs + (Math.floor(duration / OPEN_REC_UNIT_MS) + 1) * OPEN_REC_UNIT_MS;
}
function openRecSourceOf(video) {
  const raw = typeof video.getAttribute === 'function' ? video.getAttribute('src') : video.src;
  const match = /^\/api\/recordings\/open\/([^/?#]+)\/snapshot\.mp4(?:\?frags=(\d+))?/.exec(raw || '');
  return match ? { id: decodeURIComponent(match[1]), frags: match[2] ? Number(match[2]) : 0, raw } : null;
}
function openRecWanted() {
  if (document.visibilityState !== 'visible') return false;
  if (!selectedCameras.length) return false;
  if (loadDataTimeoutId !== null || timelineAbort !== null) return false;
  return localDateKey(currentDate) === localDateKey(new Date());
}
async function openRecFetchState(cameraId) {
  const controller = new AbortController(), timer = setTimeout(() => controller.abort(), OPEN_REC_FETCH_TIMEOUT_MS);
  try {
    const response = await fetch(OPEN_REC_PREFIX + 'state?camera_id=' + encodeURIComponent(cameraId), { credentials: 'same-origin', cache: 'no-store', signal: controller.signal });
    if (!response.ok) return null;
    const state = await response.json();
    return state && typeof state === 'object' && !Array.isArray(state) ? state : null;
  } catch (error) {
    return null;
  } finally {
    clearTimeout(timer);
  }
}
// An answer that could not be had (null) changes nothing. An answer that says nothing can be played removes
// the entry. A known entry keeps its object while it is the same open file, so a session holding it keeps working.
function openRecApply(results) {
  let changed = false;
  results.forEach(([cameraId, state]) => {
    if (state === null) return;
    const entry = openRecEntries.get(cameraId);
    if (!state.available || !state.id || !(state.fragments > 0)) {
      if (entry) { openRecRotated(entry); openRecClose(entry); changed = true; }
      return;
    }
    const start = Date.parse(state.started_at);
    if (!Number.isFinite(start)) return;
    if (entry && entry.open_id === state.id) {
      if (entry.open_fragments !== state.fragments) {
        entry.open_fragments = state.fragments;
        entry.open_duration_ms = state.duration_ms;
        entry.end_time = new Date(openRecBlockEnd(Date.parse(entry.start_time), state.duration_ms)).toISOString();
        entry.file_path = openRecSnapshotPath(state.id, state.fragments);
        changed = true;
      }
      return;
    }
    if (entry) { openRecRotated(entry); openRecClose(entry); }
    const camera = allCameras.find(cam => cam.id === cameraId);
    const segment = {
      camera_id: cameraId, camera_name: camera ? camera.name : cameraId,
      start_time: new Date(start).toISOString(), end_time: new Date(openRecBlockEnd(start, state.duration_ms)).toISOString(),
      file_path: openRecSnapshotPath(state.id, state.fragments), size: 0,
      in_progress: true, open_id: state.id, open_fragments: state.fragments, open_duration_ms: state.duration_ms
    };
    openRecEntries.set(cameraId, segment);
    timelineSegments.push(segment);
    changed = true;
  });
  if (changed) {
    if (typeof invalidateCellIntervals === 'function') invalidateCellIntervals();
    renderTimeline();
  }
  return changed;
}
// The muxer closed the file this entry stands for (or the session ended). A viewer who was playing it, even
// one whose playback has just stopped because the old snapshot can no longer be read, is moved on to the same
// moment in the published recording as soon as the timeline lists it. With several cameras each one plays its snapshot to
// the end and then moves on by itself (continuePlaybackCells), so the others are not interrupted.
function openRecRotated(entry) {
  if (getOrderedSelectedCameras().length > 1) return;
  const start = Date.parse(entry.start_time);
  if (!Number.isFinite(start)) return;
  for (const video of videoPlayers) {
    if (!video || !Number.isFinite(video.currentTime)) continue;
    const source = openRecSourceOf(video);
    if (!source || source.id !== entry.open_id || !openRecWasPlaying.get(video)) continue;
    const now = Date.now();
    openRecResume = { camera: entry.camera_id, time: start + video.currentTime * 1000, follow: { id: entry.open_id, start }, seek: lastSeekTime, list: timelineSegments, until: now + OPEN_REC_RESUME_MS, nudgeAt: now + OPEN_REC_NUDGE_FIRST_MS };
    return;
  }
}
// Whether the viewer wants to be playing: set while it plays, cleared by a pause, kept through a media error.
function openRecTrack(video) {
  if (!openRecSourceOf(video)) return;
  if (isPlaying && !video.paused) openRecWasPlaying.set(video, true);
  else if (!isPlaying && video.paused && !video.error) openRecWasPlaying.set(video, false);
}
// Gives up when the viewer seeks elsewhere or the day is reloaded (the list is replaced), or after a minute.
function openRecResumeStep() {
  const resume = openRecResume;
  if (!resume) return;
  const now = Date.now();
  if (resume.list !== timelineSegments || lastSeekTime !== resume.seek || now > resume.until) { openRecResume = null; return; }
  if (document.visibilityState !== 'visible') return;
  const published = timelineSegments.some(segment => !segment.in_progress && segment.camera_id === resume.camera
    && Date.parse(segment.start_time) <= resume.time && resume.time < Date.parse(segment.end_time));
  if (published) {
    // The old snapshot may have played on since the rotation was seen: continue from where it got to, not from where
    // it was, or the footage in between is shown twice.
    let time = resume.time;
    if (resume.follow) {
      for (const video of videoPlayers) {
        if (!video || !Number.isFinite(video.currentTime)) continue;
        const source = openRecSourceOf(video);
        if (source && source.id === resume.follow.id) time = Math.max(time, resume.follow.start + video.currentTime * 1000);
      }
    }
    openRecResume = null; seekToTime(new Date(time)); return;
  }
  if (now >= resume.nudgeAt) {
    resume.nudgeAt = now + OPEN_REC_NUDGE_MS;
    if (typeof timelineRefreshSchedule === 'function') timelineRefreshSchedule(0);
  }
}
// The muxer closed the file this entry stands for. The block stays on the timeline as it was drawn (blue, with the
// head unit now part of it) until the published recording of the same start is listed (or a minute has passed), and a
// timeline refresh is asked for meanwhile. Without this the block would vanish for the seconds publication takes. Its
// snapshot is gone, so a click on it is held (openRecHoldClosing) until the recording is listed.
function openRecClose(entry) {
  openRecEntries.delete(entry.camera_id);
  entry.closing = true;
  const now = Date.now();
  openRecClosing.push({ entry, until: now + OPEN_REC_CLOSING_MS, nudgeAt: now + OPEN_REC_NUDGE_FIRST_MS });
}
function openRecClosingStep() {
  if (!openRecClosing.length) return;
  const now = Date.now();
  let removed = false;
  openRecClosing = openRecClosing.filter(item => {
    const index = timelineSegments.indexOf(item.entry);
    if (index < 0) return false;
    const start = Date.parse(item.entry.start_time);
    const published = timelineSegments.some(segment => !segment.in_progress && segment.camera_id === item.entry.camera_id
      && Math.abs(Date.parse(segment.start_time) - start) <= OPEN_REC_MATCH_MS);
    if (published || now > item.until) { timelineSegments.splice(index, 1); removed = true; return false; }
    if (now >= item.nudgeAt && document.visibilityState === 'visible') {
      item.nudgeAt = now + OPEN_REC_NUDGE_MS;
      if (typeof timelineRefreshSchedule === 'function') timelineRefreshSchedule(0);
    }
    return true;
  });
  if (removed) {
    if (typeof invalidateCellIntervals === 'function') invalidateCellIntervals();
    renderTimeline();
  }
}
// Back off once in absolute time, before assigning file offsets. Stay inside every file covering
// the selection. In particular a missing camera or an amber head alongside published footage
// must not pull that footage back to another recording.
function openRecLagged(time) {
  const ms = time && typeof time.getTime === 'function' ? time.getTime() : NaN;
  const cameras = getOrderedSelectedCameras();
  if (!Number.isFinite(ms) || !openRecEntries.size) return time;
  let earliest = -Infinity, limit = ms;
  for (const camera of cameras) {
    const entry = cameras.length === 1 ? openRecEntries.get(camera) :
      firstCellInterval(camera, ms, ms, item => item.file_path && !item.closing);
    if (!entry) continue;
    const start = Date.parse(entry.start_time);
    if (!(start <= ms && ms < Date.parse(entry.end_time))) continue;
    if (entry.in_progress) {
      const duration = entry.open_duration_ms;
      if (!(duration > 0) || (cameras.length > 1 && ms >= openRecBlockEnd(start, duration) - OPEN_REC_UNIT_MS)) continue;
      limit = Math.min(limit, start + duration - OPEN_REC_LAG_S * 1000);
    }
    earliest = Math.max(earliest, start);
  }
  limit = Math.max(earliest, limit);
  if (limit === ms) return time;
  currentTimePosition = limit;
  return new Date(limit);
}
// The parts of the open blocks a viewer cannot play yet, as {camera_id, start, end} in milliseconds: for each running
// file, the unit that holds the end of its newest snapshot (the recording head). A file that has just been closed has
// none; clicks on it are held instead.
function openRecUnplayableSpans() {
  const spans = [];
  timelineSegments.forEach(segment => {
    if (!segment.in_progress || segment.closing) return;
    const start = Date.parse(segment.start_time), end = Date.parse(segment.end_time);
    if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start) return;
    const duration = segment.open_duration_ms > 0 ? segment.open_duration_ms : 0;
    const from = start + Math.floor(duration / OPEN_REC_UNIT_MS) * OPEN_REC_UNIT_MS;
    if (end > from) spans.push({ camera_id: segment.camera_id, start: from, end });
  });
  return spans;
}
// Whether a click on the timeline at this time lands in one of those parts and nothing else the viewer selected has
// footage there (a published recording of another selected camera does).
function openRecUnplayableAt(time) {
  const ms = time && typeof time.getTime === 'function' ? time.getTime() : NaN;
  if (!Number.isFinite(ms)) return false;
  const cameras = getOrderedSelectedCameras();
  if (!openRecUnplayableSpans().some(span => cameras.includes(span.camera_id) && span.start <= ms && ms < span.end)) return false;
  return !timelineSegments.some(segment => !segment.in_progress && cameras.includes(segment.camera_id)
    && Date.parse(segment.start_time) <= ms && ms < Date.parse(segment.end_time));
}
// Play after playback ran dry inside the open block: start again from the position that is still selected. Only the
// open block: after a media error in a published recording the page asks for a new selection on purpose (the browser
// acceptance run checks that), and this must not undo it.
function openRecCanRestart() {
  if (isPlaying || !Number.isFinite(currentTimePosition)) return false;
  const sessions = videoPlayers.filter(Boolean).map(video => playbackSessions.get(video)).filter(session => session && session.valid());
  if (sessions.length || mediaCleanups.length || pendingVideoTimeouts.length || seekTimeoutId !== null) return false;
  const cameras = getOrderedSelectedCameras();
  return timelineSegments.some(segment => segment.in_progress && cameras.includes(segment.camera_id)
    && currentTimePosition >= Date.parse(segment.start_time) && currentTimePosition <= Date.parse(segment.end_time));
}
function openRecPlayingOpen() {
  return isPlaying && videoPlayers.some(video => video && !video.paused && openRecSourceOf(video));
}
// A click on the block of a file that has just been closed: its snapshot is gone and the published recording is not
// listed yet. The seek is not made now; the hand-off that follows a rotation makes it when the recording is listed,
// and gives up if the viewer seeks elsewhere first.
function openRecHoldClosing(time) {
  const ms = time && typeof time.getTime === 'function' ? time.getTime() : NaN;
  const cameras = getOrderedSelectedCameras();
  if (!Number.isFinite(ms) || cameras.length !== 1) return false;
  const camera = cameras[0];
  const held = openRecClosing.some(item => item.entry.camera_id === camera && timelineSegments.includes(item.entry)
    && Date.parse(item.entry.start_time) <= ms && ms < Date.parse(item.entry.end_time));
  if (!held) return false;
  const published = timelineSegments.some(segment => !segment.in_progress && segment.camera_id === camera
    && Date.parse(segment.start_time) <= ms && ms < Date.parse(segment.end_time));
  if (published) return false;
  const now = Date.now();
  openRecResume = { camera, time: ms, seek: lastSeekTime, list: timelineSegments, until: now + OPEN_REC_RESUME_MS, nudgeAt: now + OPEN_REC_NUDGE_FIRST_MS };
  return true;
}
// A click on a running block when the page has not heard from the server for a moment: the file may have been rotated
// since, and its snapshot would answer 404. The state is asked for first and the seek is made, or held, after it.
function openRecNeedsVerify(time) {
  if (Date.now() - openRecLastApplied < OPEN_REC_FRESH_MS) return null;
  const ms = time && typeof time.getTime === 'function' ? time.getTime() : NaN;
  const cameras = getOrderedSelectedCameras();
  if (!Number.isFinite(ms) || cameras.length !== 1) return null;
  const entry = openRecEntries.get(cameras[0]);
  if (!entry || !(ms >= Date.parse(entry.start_time) && ms < Date.parse(entry.end_time))) return null;
  return entry.camera_id;
}
async function openRecVerifyThenSeek(camera, time) {
  const token = openRecVerifyToken, list = timelineSegments;
  const state = await openRecFetchState(camera);
  if (token !== openRecVerifyToken) return;
  if (state !== null && list === timelineSegments) openRecApply([[camera, state]]);
  openRecLastApplied = Date.now();
  seekToTime(time);
}
// The snapshot of a running file ended and no recording follows it. Right after a rotation the page may not know yet
// that the file was closed, and the hand-off to the published recording is what continues playback, so the message is
// held back for a moment and only shown if the file turns out not to have been closed.
function openRecEndedHold(segment, giveUp) {
  if (!segment || !segment.in_progress) return false;
  const generation = seekGeneration, seek = lastSeekTime;
  const pending = () => segment.closing || (openRecResume && openRecResume.camera === segment.camera_id);
  if (pending()) return true;
  openRecLastState = 0;
  setTimeout(() => {
    if (generation !== seekGeneration || seek !== lastSeekTime || pending()) return;
    giveUp();
  }, OPEN_REC_ENDED_GRACE_MS);
  return true;
}
// The snapshot that is playing could not be read any further. When the file was closed at that moment, the server no longer
// has the snapshot, and the published recording continues playback from the same position. This can happen before the page
// has seen the video playing or knows that the file was closed, so both are made sure of here. The message is only shown
// if the file turns out not to have been closed.
function openRecFailedHold(session, giveUp) {
  const segment = session.segment;
  if (!isPlaying || !segment || !segment.in_progress) return false;
  openRecWasPlaying.set(session.video, true);
  if (segment.closing && !openRecResume) openRecRotated(segment);
  return openRecEndedHold(segment, giveUp);
}
seekToTime = function (time) {
  openRecVerifyToken++;
  if (openRecHoldClosing(time)) return true;
  const camera = openRecNeedsVerify(time);
  if (camera !== null) { openRecVerifyThenSeek(camera, time); return true; }
  return openRecOriginalSeekToTime.apply(this, arguments);
};
performSeek = function (time, generation = seekGeneration, ...rest) {
  const target = openRecLagged(time);
  openRecWant = target && typeof target.getTime === 'function' ? { ms: target.getTime(), generation } : null;
  return openRecOriginalPerformSeek(target, generation, ...rest);
};
togglePlayPause = function () {
  if (openRecCanRestart()) { seekToTime(new Date(currentTimePosition)); return undefined; }
  return openRecOriginalToggle.apply(this, arguments);
};
// For a load of the day's list (playback-timeline-load.js): the states of the cameras, or null when the day has none.
async function openRecLoadStates(day, cameras) {
  if (day !== localDateKey(new Date())) return null;
  const answers = await Promise.all(cameras.map(openRecFetchState));
  return cameras.map((id, index) => [id, answers[index]]);
}
// Forgets the entries of the list before and, with the states that came with the new one, adds its open recordings.
function openRecUseList(states = null) {
  openRecList = timelineSegments;
  openRecEntries.clear();
  if (!states) return;
  openRecLastApplied = Date.now();
  openRecApply(states);
}
async function openRecPollOnce() {
  if (openRecBusy || !openRecWanted()) return false;
  const version = timelineRequestVersion, day = localDateKey(currentDate), cameras = [...selectedCameras];
  openRecBusy = true;
  try {
    const answers = await Promise.all(cameras.map(openRecFetchState));
    if (version !== timelineRequestVersion || day !== localDateKey(currentDate) || JSON.stringify(cameras) !== JSON.stringify(selectedCameras)) return false;
    openRecLastApplied = Date.now();
    return openRecApply(cameras.map((id, index) => [id, answers[index]]));
  } finally {
    openRecBusy = false;
  }
}
function openRecStillCurrent(video, index, generation) {
  return generation === seekGeneration && videoPlayers[index] === video && isPlaying;
}
function openRecOnce(element, name, ms) {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => { done(); reject(new Error('timeout waiting for ' + name)); }, ms);
    const ok = () => { done(); resolve(); }, bad = () => { done(); reject(new Error('media error')); };
    function done() { clearTimeout(timer); element.removeEventListener(name, ok); element.removeEventListener('error', bad); }
    element.addEventListener(name, ok);
    element.addEventListener('error', bad);
  });
}
function openRecMakeVideo(from) {
  const video = document.createElement('video');
  video.className = from.className;
  video.controls = false;
  video.muted = from.muted;
  video.preload = 'auto';
  video.playbackRate = playbackSpeed;
  video.style.cssText = from.style.cssText;
  video.style.display = 'none';
  from.parentElement.insertBefore(video, from.nextSibling);
  return video;
}
function openRecDiscard(video) {
  try { video.pause(); video.removeAttribute('src'); video.load(); } catch (error) { /* a discarded element needs no more care */ }
  if (typeof video.remove === 'function') video.remove();
}
// The newer snapshot is loaded into a second element, moved to where the first one is, and used only if it
// plays there. The page's references (the player list, the session, the continuation handlers) then point
// at the new element, and the old one is dropped.
async function openRecSwap(from, index, source) {
  openRecSwapping.add(from);
  const generation = seekGeneration;
  let to = null;
  try {
    const entry = [...openRecEntries.values()].find(item => item.open_id === source.id);
    if (!entry) { openRecNoSwap.add(from); return; }
    const state = await openRecFetchState(entry.camera_id);
    if (!openRecStillCurrent(from, index, generation)) return;
    if (!state || !state.available || state.id !== source.id) { openRecNoSwap.add(from); return; }
    if (!(state.fragments > source.frags)) { openRecRetryAt.set(from, Date.now() + OPEN_REC_RETRY_MS); return; }
    const multi = getOrderedSelectedCameras().length > 1;
    const target = from.currentTime + 0.25;
    to = openRecMakeVideo(from);
    const ready = openRecOnce(to, 'canplay', OPEN_REC_SWAP_TIMEOUT_MS);
    to.src = openRecSnapshotPath(state.id, state.fragments) + '#t=' + target.toFixed(2);
    await ready;
    if (!openRecStillCurrent(from, index, generation)) { openRecDiscard(to); return; }
    if (Math.abs(to.currentTime - target) > 0.5) {
      if (multi && (!Number.isFinite(to.duration) || target > to.duration - 0.5)) { openRecDiscard(to); openRecNoSwap.add(from); return; }
      const seeked = openRecOnce(to, 'seeked', OPEN_REC_SWAP_TIMEOUT_MS);
      to.currentTime = target;
      await seeked;
      if (!openRecStillCurrent(from, index, generation)) { openRecDiscard(to); return; }
    }
    await to.play();
    if (!openRecStillCurrent(from, index, generation)) { openRecDiscard(to); return; }
    if (Math.abs(to.currentTime - target) > OPEN_REC_LANDING_S) { openRecNoSwap.add(from); openRecDiscard(to); return; }
    // Loading and starting the replacement can take longer than the fragment hint anticipated.
    if (multi) {
      const offset = () => Math.max(from.currentTime, openRecClockOffset(entry));
      const handoff = offset();
      if (handoff - to.currentTime > 0.25) {
        if (!Number.isFinite(to.duration) || handoff > to.duration - 0.5) { openRecDiscard(to); openRecNoSwap.add(from); return; }
        const seeked = openRecOnce(to, 'seeked', OPEN_REC_SWAP_TIMEOUT_MS);
        to.currentTime = handoff;
        await seeked;
        if (!openRecStillCurrent(from, index, generation)) { openRecDiscard(to); return; }
        if (Math.abs(to.currentTime - offset()) > 0.5) { openRecDiscard(to); openRecNoSwap.add(from); return; }
      }
    }
    to.style.display = from.style.display;
    from.style.display = 'none';
    videoPlayers[index] = to;
    openRecAdopted.set(to, attachPlaybackSession(to, index, generation));
    attachPlaybackContinuation(to, index, entry, generation);
    openRecDiscard(from);
    to = null;
  } catch (error) {
    if (to) openRecDiscard(to);
    openRecRetryAt.set(from, Date.now() + 2 * OPEN_REC_RETRY_MS);
  } finally {
    openRecSwapping.delete(from);
  }
}
// The page entered a growing file at the end of the part the browser had read, short of the position the seek wanted:
// the video stays hidden and does not play until openRecRelease. False when there is nothing to wait for.
function openRecDefer(video, session) {
  if (!session || !video || !video.style) return false;
  session.deferred = true;
  video.style.visibility = 'hidden';
  return true;
}
// Shows the video again and starts it if the viewer still wants to play. Called once the position has moved on or the
// wait has ended.
function openRecRelease(video, session) {
  if (!session || !session.deferred) return;
  session.deferred = false;
  if (video && video.style) video.style.visibility = '';
  playSession(session);
}
// Like openRecRelease, but after a move to a new position: the browser keeps showing the frame it had (the first one of
// the file) until the seek has finished, so the video stays hidden until then. Gives up waiting after
// OPEN_REC_SEEKED_WAIT_MS, and does nothing when the session has been replaced meanwhile.
function openRecReleaseAfterSeek(video, session) {
  if (!session || !session.deferred) return;
  let done = false;
  const go = () => {
    if (done) return;
    done = true;
    clearTimeout(timer);
    video.removeEventListener('seeked', go);
    if (session.valid()) openRecRelease(video, session);
  };
  const timer = setTimeout(go, OPEN_REC_SEEKED_WAIT_MS);
  video.addEventListener('seeked', go);
}
function openRecClockOffset(entry) {
  const clock = playbackClock();
  return clock === null ? 0 : (clock - Date.parse(entry.start_time)) / 1000;
}
// Where the last seek wanted to start in the file of this session's snapshot, in seconds, or null.
function openRecWantedOffset(session, source) {
  const want = Number.isFinite(session.joinedAt) ? { ms: session.joinedAt, generation: session.generation } : openRecWant;
  if (!want || want.generation !== session.generation) return null;
  const entry = session.segment || timelineSegments.find(item => item.open_id === source.id);
  const offset = (want.ms - (entry ? Date.parse(entry.start_time) : NaN)) / 1000;
  return Number.isFinite(offset) && offset >= 0 ? offset : null;
}
// A playback session is adopted once. When the seek that started it is known, playback moves to the position that
// seek wanted as soon as the video's duration reaches it: a browser may report only the part of the snapshot it has
// read when the metadata is ready, and the page enters the file before the end of that part. After
// OPEN_REC_DURATION_WAIT_MS the position is left where it is. A video whose duration is not known yet (Infinity) is
// waited for in the same way, and never sought: the position is only set once the duration covers it. When the
// position has to be moved, the video is shown only once the seek has finished (openRecReleaseAfterSeek).
// A late camera can advance to the running clock, but never backs off independently. Without a known seek, a
// session that began closer than OPEN_REC_LAG_S to the end of its snapshot is moved back to OPEN_REC_LAG_S before it.
function openRecWatch(video, index) {
  const source = openRecSourceOf(video);
  if (!source) return;
  const session = playbackSessions.get(video);
  if (!session || !session.valid()) return;
  const duration = video.duration;
  if (!Number.isFinite(duration) || duration <= 0) {
    if (openRecAdopted.get(video) === session) return;
    if (!openRecSeenAt.has(session)) openRecSeenAt.set(session, Date.now());
    if (Date.now() - openRecSeenAt.get(session) >= OPEN_REC_DURATION_WAIT_MS) { openRecAdopted.set(video, session); openRecRelease(video, session); }
    return;
  }
  if (openRecAdopted.get(video) !== session) {
    const wanted = openRecWantedOffset(session, source);
    if (wanted !== null) {
      if (!openRecSeenAt.has(session)) openRecSeenAt.set(session, Date.now());
      if (wanted <= duration - 0.5) {
        const multi = session.segment && getOrderedSelectedCameras().length > 1;
        // Metadata can precede the first decodable frame. Adopt a running tile only when ready.
        if (multi && !session.deferred && (video.seeking || video.readyState < 3)) return;
        let target = wanted;
        if (multi && isPlaying) {
          const offset = openRecClockOffset(session.segment);
          if (offset <= duration - 0.5) target = Math.max(target, offset);
          else if (session.deferred && Date.now() - openRecSeenAt.get(session) < OPEN_REC_DURATION_WAIT_MS) return;
        }
        openRecAdopted.set(video, session);
        const delta = target - video.currentTime;
        const move = multi ? delta > 0.25 : Math.abs(delta) > 1;
        if (session.deferred ? delta !== 0 : move) {
          video.currentTime = target;
          openRecReleaseAfterSeek(video, session);
          return;
        }
        openRecRelease(video, session);
        return;
      }
      if (Date.now() - openRecSeenAt.get(session) >= OPEN_REC_DURATION_WAIT_MS) { openRecAdopted.set(video, session); openRecRelease(video, session); }
      return;
    }
    openRecAdopted.set(video, session);
    const limit = Math.max(0, duration - OPEN_REC_LAG_S);
    if (video.currentTime > limit) video.currentTime = limit;
    openRecRelease(video, session);
    return;
  }
  if (!isPlaying || video.paused || video.seeking || openRecSwapping.has(video) || openRecNoSwap.has(video)) return;
  if (duration - video.currentTime > OPEN_REC_NEAR_END_S) return;
  if (Date.now() < (openRecRetryAt.get(video) || 0)) return;
  openRecSwap(video, index, source);
}
function openRecTick() {
  const now = Date.now();
  if (openRecList !== timelineSegments) {
    openRecUseList();
    openRecLastState = 0;
  }
  if (now - openRecLastState >= (openRecPlayingOpen() || openRecClosing.length ? OPEN_REC_STATE_PLAYING_MS : OPEN_REC_STATE_MS)) {
    openRecLastState = now;
    openRecPollOnce().catch(() => {});
  }
  videoPlayers.forEach((video, index) => { if (video) { openRecTrack(video); openRecWatch(video, index); } });
  openRecResumeStep();
  openRecClosingStep();
  // A camera can be waiting for a file that is still growing or not listed yet, with no other one playing.
  if (typeof continuePlaybackCells === 'function') continuePlaybackCells();
}
function startOpenRecording() {
  if (openRecTimer !== null) return;
  openRecTimer = setInterval(openRecTick, OPEN_REC_TICK_MS);
}
if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', startOpenRecording); else startOpenRecording();
