// Keeps the selected day's timeline current while the page is open.
//
// It asks the server what changed and merges the answer into the list the
// timeline already draws. It never rebuilds the video grid, never reloads the
// day and never touches a playing video. Its requests carry
// X-SimpleNVR-Background, so they do not extend the login session: a page left
// open still times out, and the existing /auth/session probe sends it to the
// login screen.
//
// The event markers are kept current the same way: each refresh also fetches
// the event list, and the markers are rebuilt only when that list changed.
const TIMELINE_REFRESH_MS = 15000;
const TIMELINE_REFRESH_MAX_MS = 120000;
const TIMELINE_REFRESH_TIMEOUT_MS = 10000;
let timelineRefreshTimer = null, timelineRefreshBusy = false, timelineRefreshFailures = 0;
let timelineRefreshQuery = null, timelineRefreshEtag = null, timelineRefreshList = null;
let timelineRefreshEventsBusy = false;

function timelineRefreshWanted() {
  if (document.visibilityState !== 'visible') return false;
  if (!selectedCameras.length) return false;
  if (loadDataTimeoutId !== null || timelineAbort !== null) return false;
  return localDateKey(currentDate) === localDateKey(new Date());
}
function timelineRefreshDelay() {
  return Math.min(TIMELINE_REFRESH_MAX_MS, TIMELINE_REFRESH_MS * 2 ** Math.min(timelineRefreshFailures, 3));
}
// Segments that are still listed keep their objects, so anything holding one
// (a playback session, for example) keeps working. The list itself is changed in
// place and only the canvas is redrawn.
//
// The entries for recordings that are still being written (in_progress) are not
// part of this answer. playback-open-recording.js keeps them, so they are carried
// over as they are.
function mergeRefreshedTimelineSegments(next) {
  const known = new Map(timelineSegments.map(segment => [segment.file_path, segment]));
  const open = timelineSegments.filter(segment => segment.in_progress);
  const merged = next.map(segment => known.get(segment.file_path) || segment).concat(open);
  if (merged.length === timelineSegments.length && merged.every((segment, index) => segment === timelineSegments[index])) return false;
  timelineSegments.splice(0, timelineSegments.length, ...merged);
  renderTimeline();
  return true;
}
// The validator is sent only while the list on screen is the one it was issued
// for. A normal load replaces the array, which drops the validator, so the next
// poll is unconditional.
async function timelineRefreshOnce() {
  if (timelineRefreshBusy || !timelineRefreshWanted()) return false;
  const version = timelineRequestVersion, day = localDateKey(currentDate), cameras = [...selectedCameras];
  let query;
  try {
    const bounds = timelineWindowForDay(day);
    query = `start_time=${encodeURIComponent(bounds.start_time)}&end_time=${encodeURIComponent(bounds.end_time)}`;
  } catch (error) { return false; }
  const headers = { 'X-SimpleNVR-Background': '1' };
  if (timelineRefreshEtag && timelineRefreshQuery === query && timelineRefreshList === timelineSegments) headers['If-None-Match'] = timelineRefreshEtag;
  const controller = new AbortController(), timeout = setTimeout(() => controller.abort(), TIMELINE_REFRESH_TIMEOUT_MS);
  timelineRefreshBusy = true;
  try {
    const response = await fetch(`/api/timeline/recordings?${query}`, { headers, credentials: 'same-origin', cache: 'no-store', signal: controller.signal });
    if (response.status === 304) { timelineRefreshFailures = 0; return false; }
    if (!response.ok) throw new Error('Timeline refresh failed');
    const segments = await response.json();
    if (!Array.isArray(segments)) throw new Error('Invalid timeline response');
    timelineRefreshFailures = 0;
    if (version !== timelineRequestVersion || day !== localDateKey(currentDate) || JSON.stringify(cameras) !== JSON.stringify(selectedCameras)) return false;
    const changed = mergeRefreshedTimelineSegments(segments.filter(segment => cameras.includes(segment.camera_id)));
    timelineRefreshQuery = query; timelineRefreshEtag = response.headers.get('ETag'); timelineRefreshList = timelineSegments;
    return changed;
  } catch (error) {
    timelineRefreshFailures++;
    return false;
  } finally {
    clearTimeout(timeout);
    timelineRefreshBusy = false;
  }
}
// The event list is the same one the page loaded at the start (allEvents). It is
// replaced, and the markers of the day on screen rebuilt and drawn, only when an
// event was added or removed. A failed or unusable answer changes nothing and
// does not count toward the back-off of the recordings poll.
function timelineRefreshSameEvents(next) {
  const known = typeof allEvents !== 'undefined' && Array.isArray(allEvents) ? allEvents : [];
  return known.length === next.length && known.every((event, index) => event && next[index] && event.id === next[index].id);
}
async function timelineRefreshEvents() {
  if (timelineRefreshEventsBusy || typeof loadTimelineEvents !== 'function' || !timelineRefreshWanted()) return false;
  const version = timelineRequestVersion, day = localDateKey(currentDate);
  const controller = new AbortController(), timeout = setTimeout(() => controller.abort(), TIMELINE_REFRESH_TIMEOUT_MS);
  timelineRefreshEventsBusy = true;
  try {
    const response = await fetch('/api/events/list', { headers: { 'X-SimpleNVR-Background': '1' }, credentials: 'same-origin', cache: 'no-store', signal: controller.signal });
    if (!response.ok) return false;
    const events = await response.json();
    if (!Array.isArray(events) || timelineRefreshSameEvents(events)) return false;
    if (version !== timelineRequestVersion || day !== localDateKey(currentDate)) return false;
    allEvents = events;
    if (typeof window === 'object' && window) window.allEvents = events;
    loadTimelineEvents(day);
    renderTimeline();
    return true;
  } catch (error) {
    return false;
  } finally {
    clearTimeout(timeout);
    timelineRefreshEventsBusy = false;
  }
}
function timelineRefreshSchedule(delay = timelineRefreshDelay()) {
  if (timelineRefreshTimer !== null) clearTimeout(timelineRefreshTimer);
  timelineRefreshTimer = setTimeout(timelineRefreshTick, delay);
}
async function timelineRefreshTick() {
  timelineRefreshTimer = null;
  try { await timelineRefreshOnce(); await timelineRefreshEvents(); } finally { timelineRefreshSchedule(); }
}
function startTimelineRefresh() {
  document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'visible') timelineRefreshSchedule(0); });
  timelineRefreshSchedule();
}
if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', startTimelineRefresh); else startTimelineRefresh();
