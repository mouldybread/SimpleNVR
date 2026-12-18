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
//     (Firefox reads it from the start) keeps the old element and plays it to its end.
// None of its requests renews the login session: the server serves everything under /api/recordings/open/
// without saving the session, so a page left open still times out.
const OPEN_REC_PREFIX = '/api/recordings/open/';
const OPEN_REC_LAG_S = 10;
const OPEN_REC_NEAR_END_S = 3;
const OPEN_REC_LANDING_S = 1.5;
const OPEN_REC_STATE_MS = 5000;
const OPEN_REC_END_MS = 5000;
const OPEN_REC_TICK_MS = 250;
const OPEN_REC_RETRY_MS = 1000;
const OPEN_REC_FETCH_TIMEOUT_MS = 8000;
const OPEN_REC_SWAP_TIMEOUT_MS = 8000;
let openRecEntries = new Map(), openRecList = null, openRecBusy = false, openRecTimer = null;
let openRecLastState = 0, openRecLastEnd = 0;
const openRecAdopted = new WeakMap(), openRecSwapping = new WeakSet(), openRecNoSwap = new WeakSet(), openRecRetryAt = new WeakMap();

function openRecSnapshotPath(id, frags) {
  return OPEN_REC_PREFIX + encodeURIComponent(id) + '/snapshot.mp4' + (frags > 0 ? '?frags=' + frags : '');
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
function openRecRemove(cameraId) {
  const entry = openRecEntries.get(cameraId);
  openRecEntries.delete(cameraId);
  const index = timelineSegments.indexOf(entry);
  if (index >= 0) timelineSegments.splice(index, 1);
}
// An answer that could not be had (null) changes nothing. An answer that says nothing can be played removes
// the entry. A known entry keeps its object while it is the same open file, so a session holding it keeps working.
function openRecApply(results) {
  let changed = false;
  const now = Date.now();
  results.forEach(([cameraId, state]) => {
    if (state === null) return;
    const entry = openRecEntries.get(cameraId);
    if (!state.available || !state.id || !(state.fragments > 0)) {
      if (entry) { openRecRemove(cameraId); changed = true; }
      return;
    }
    const start = Date.parse(state.started_at);
    if (!Number.isFinite(start)) return;
    if (entry && entry.open_id === state.id) {
      if (entry.open_fragments !== state.fragments) {
        entry.open_fragments = state.fragments;
        entry.file_path = openRecSnapshotPath(state.id, state.fragments);
        changed = true;
      }
      return;
    }
    if (entry) openRecRemove(cameraId);
    const camera = allCameras.find(cam => cam.id === cameraId);
    const segment = {
      camera_id: cameraId, camera_name: camera ? camera.name : cameraId,
      start_time: new Date(start).toISOString(), end_time: new Date(now).toISOString(),
      file_path: openRecSnapshotPath(state.id, state.fragments), size: 0,
      in_progress: true, open_id: state.id, open_fragments: state.fragments
    };
    openRecEntries.set(cameraId, segment);
    timelineSegments.push(segment);
    changed = true;
  });
  if (changed) renderTimeline();
  return changed;
}
async function openRecPollOnce() {
  if (openRecBusy || !openRecWanted()) return false;
  const version = timelineRequestVersion, day = localDateKey(currentDate), cameras = [...selectedCameras];
  openRecBusy = true;
  try {
    const answers = await Promise.all(cameras.map(openRecFetchState));
    if (version !== timelineRequestVersion || day !== localDateKey(currentDate) || JSON.stringify(cameras) !== JSON.stringify(selectedCameras)) return false;
    return openRecApply(cameras.map((id, index) => [id, answers[index]]));
  } finally {
    openRecBusy = false;
  }
}
// The open block ends now. Only the canvas is redrawn.
function openRecExtend() {
  if (!openRecEntries.size) return false;
  const end = new Date().toISOString();
  openRecEntries.forEach(entry => { entry.end_time = end; });
  renderTimeline();
  return true;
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
    const target = from.currentTime + 0.25;
    to = openRecMakeVideo(from);
    const ready = openRecOnce(to, 'canplay', OPEN_REC_SWAP_TIMEOUT_MS);
    to.src = openRecSnapshotPath(state.id, state.fragments) + '#t=' + target.toFixed(2);
    await ready;
    if (!openRecStillCurrent(from, index, generation)) { openRecDiscard(to); return; }
    if (Math.abs(to.currentTime - target) > 0.5) {
      const seeked = openRecOnce(to, 'seeked', OPEN_REC_SWAP_TIMEOUT_MS);
      to.currentTime = target;
      await seeked;
    }
    await to.play();
    if (!openRecStillCurrent(from, index, generation)) { openRecDiscard(to); return; }
    if (Math.abs(to.currentTime - target) > OPEN_REC_LANDING_S) { openRecNoSwap.add(from); openRecDiscard(to); return; }
    to.style.display = from.style.display;
    from.style.display = 'none';
    videoPlayers[index] = to;
    openRecAdopted.set(to, attachPlaybackSession(to, index, generation));
    attachSingleCameraContinuation(to, index, entry, generation);
    openRecDiscard(from);
    to = null;
  } catch (error) {
    if (to) openRecDiscard(to);
    openRecRetryAt.set(from, Date.now() + 2 * OPEN_REC_RETRY_MS);
  } finally {
    openRecSwapping.delete(from);
  }
}
// A playback session is adopted once: when it starts, it is moved back to OPEN_REC_LAG_S behind the end of its
// snapshot if it began closer than that.
function openRecWatch(video, index) {
  const source = openRecSourceOf(video);
  if (!source) return;
  const session = playbackSessions.get(video);
  if (!session || !session.valid()) return;
  const duration = video.duration;
  if (!Number.isFinite(duration) || duration <= 0) return;
  if (openRecAdopted.get(video) !== session) {
    openRecAdopted.set(video, session);
    const limit = Math.max(0, duration - OPEN_REC_LAG_S);
    if (video.currentTime > limit) video.currentTime = limit;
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
    openRecList = timelineSegments;
    openRecEntries.clear();
    openRecLastState = 0;
  }
  if (now - openRecLastState >= OPEN_REC_STATE_MS) {
    openRecLastState = now;
    openRecPollOnce().catch(() => {});
  }
  if (now - openRecLastEnd >= OPEN_REC_END_MS && document.visibilityState === 'visible') {
    openRecLastEnd = now;
    openRecExtend();
  }
  videoPlayers.forEach((video, index) => { if (video) openRecWatch(video, index); });
}
function startOpenRecording() {
  if (openRecTimer !== null) return;
  openRecTimer = setInterval(openRecTick, OPEN_REC_TICK_MS);
}
if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', startOpenRecording); else startOpenRecording();
