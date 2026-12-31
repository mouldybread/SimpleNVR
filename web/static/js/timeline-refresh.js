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
  // Split responses can exceed the engine's argument limit for splice.
  timelineSegments.length = merged.length;
  for (let i = 0; i < merged.length; i++) timelineSegments[i] = merged[i];
  if (typeof invalidateCellIntervals === 'function') invalidateCellIntervals();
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
  const list = timelineSegments, key = JSON.stringify([query, cameras]);
  const current = () => version === timelineRequestVersion && day === localDateKey(currentDate) && list === timelineSegments && JSON.stringify(cameras) === JSON.stringify(selectedCameras);
  if (timelineRefreshEtag && timelineRefreshQuery === key && timelineRefreshList === list) headers['If-None-Match'] = timelineRefreshEtag;
  const controller = new AbortController(), timeout = setTimeout(() => controller.abort(), TIMELINE_REFRESH_TIMEOUT_MS);
  timelineRefreshBusy = true;
  try {
    const response = await fetch(`/api/timeline/recordings?${query}`, { headers, credentials: 'same-origin', cache: 'no-store', signal: controller.signal });
    if (!current() || controller.signal.aborted) return false;
    if (response.status === 304 && headers['If-None-Match']) { timelineRefreshFailures = 0; return false; }
    if (!response.ok) throw new Error('Timeline refresh failed');
    const segments = await response.json();
    if (!Array.isArray(segments)) throw new Error('Invalid timeline response');
    if (!current() || controller.signal.aborted) return false;
    timelineRefreshFailures = 0;
    const changed = mergeRefreshedTimelineSegments(segments.filter(segment => cameras.includes(segment.camera_id)));
    timelineRefreshQuery = key; timelineRefreshEtag = response.headers.get('ETag'); timelineRefreshList = timelineSegments;
    return changed;
  } catch (error) {
    if (current()) timelineRefreshFailures++;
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
  return known.length === next.length && JSON.stringify(known) === JSON.stringify(next);
}
async function timelineRefreshEvents() {
  if (timelineRefreshEventsBusy || typeof loadTimelineEvents !== 'function' || typeof acceptEventList !== 'function' || eventListLoading || !timelineRefreshWanted()) return false;
  const eventVersion = eventRequestVersion;
  const version = timelineRequestVersion, day = localDateKey(currentDate);
  const controller = new AbortController(), timeout = setTimeout(() => controller.abort(), TIMELINE_REFRESH_TIMEOUT_MS);
  timelineRefreshEventsBusy = true;
  try {
    const headers = { ...eventListHeaders(), 'X-SimpleNVR-Background': '1' };
    const response = await fetch('/api/events/list', { headers, credentials: 'same-origin', cache: 'no-store', signal: controller.signal });
    if (response.status === 304 || !response.ok) return false;
    const events = await response.json();
    if (!Array.isArray(events) || controller.signal.aborted || eventVersion !== eventRequestVersion || version !== timelineRequestVersion || day !== localDateKey(currentDate)) return false;
    const tag = response.headers?.get('ETag') || null;
    if (timelineRefreshSameEvents(events)) {
      eventListTag = tag; eventTaggedList = allEvents;
      return false;
    }
    return acceptEventList(events, eventVersion, tag);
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
