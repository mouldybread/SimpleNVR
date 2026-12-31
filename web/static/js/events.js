// Event log state and filtering.
let allEvents = [];
let filteredEvents = [];
let currentPage = 1;
let eventsPerPage = 25;
const COMMON_EVENT_TYPES = ['Motion Detected','Person Detected','Vehicle Detected','Intrusion','Loitering','Object Removed','Object Left Behind','Sound Alert','Line Crossing','Tamper Alert'];

let eventRequestVersion = 0, eventListLoading = false;
let eventListTag = null, eventTaggedList = null;
function eventListHeaders() {
  return eventListTag && eventTaggedList === allEvents ? { 'If-None-Match': eventListTag } : {};
}

// Event responses cover all days. Use the date on screen at completion, not
// the date when the request began. Redraw markers without touching playback.
function acceptEventList(events, version, tag = null) {
  if (version !== eventRequestVersion || !Array.isArray(events)) return false;
  allEvents = events;
  eventListTag = tag;
  eventTaggedList = events;
  window.allEvents = events;
  if (typeof loadTimelineEvents === 'function' && typeof renderTimeline === 'function' && typeof currentDate !== 'undefined') {
    loadTimelineEvents(localDateKey(currentDate));
    renderTimeline();
  }
  return true;
}
async function requestEventList(showList) {
  const version = ++eventRequestVersion;
  eventListLoading = true;
  try {
    const headers = eventListHeaders();
    const response = await fetch('/api/events/list', { headers, cache: 'no-store' });
    if (version !== eventRequestVersion) return;
    if (response.status === 304) {
      if (!headers['If-None-Match'] || headers['If-None-Match'] !== eventListHeaders()['If-None-Match']) throw new Error('Missing event snapshot');
    } else {
      if (!response.ok) throw new Error('Event request failed');
      const events = await response.json();
      if (!Array.isArray(events)) throw new Error('Invalid event list');
      if (!acceptEventList(events, version, response.headers?.get('ETag'))) return;
    }
    if (showList) {
      populateFilterDropdowns();
      applyFilters();
    }
  } catch (error) {
    if (version !== eventRequestVersion) return;
    console.error('Failed to load events:', error);
    const list = showList && document.getElementById('events-list');
    if (list) list.innerHTML = '<p class="empty-note">Failed to load events</p>';
  } finally {
    if (version === eventRequestVersion) eventListLoading = false;
  }
}
function preloadEventsForTimeline() { return requestEventList(false); }
if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', preloadEventsForTimeline);
else preloadEventsForTimeline();

function openEventsModal() {
  let modal = document.getElementById('events-modal');
  if (!modal) { createEventsModal(); modal = document.getElementById('events-modal'); }
  modal.classList.add('active'); modal.style.display = 'block'; loadEventsList();
}
function closeEventsModal() {
  const modal = document.getElementById('events-modal');
  if (!modal) return;
  modal.classList.remove('active'); modal.style.display = 'none';
}
function createEventsModal() {
  const modalHtml = `
    <div id="events-modal" class="modal">
      <div class="modal-content dialog-wide" role="dialog" aria-modal="true" aria-label="Event Log">
        <button type="button" class="close" aria-label="Close" id="close-events-modal">&times;</button>
        <h2>Event Log</h2>
        <div class="dialog-body">
          <div class="event-filters">
            <select id="events-filter-camera" aria-label="Camera"><option value="">All Cameras</option></select>
            <select id="events-filter-type" aria-label="Event type"><option value="">All Types</option></select>
            <input type="date" id="events-filter-date" aria-label="Date">
            <button id="clear-filters-btn" type="button" class="btn">Reset Filters</button>
            <div class="spacer"></div>
            <button id="refresh-events-btn" type="button" class="btn">Refresh</button>
          </div>
          <div id="events-list"><p class="empty-note">Loading events...</p></div>
        </div>
        <div class="dialog-footer">
          <button id="clear-all-events-btn" type="button" class="btn btn-danger push">Clear All Events</button>
          <span id="events-count" class="field-note"></span>
          <select id="events-per-page" aria-label="Events per page">
            <option value="10">10 per page</option><option value="25" selected>25 per page</option><option value="50">50 per page</option><option value="100">100 per page</option><option value="all">All events</option>
          </select>
          <div id="events-pagination" class="event-pages">
            <button id="first-page-btn" type="button" class="btn" aria-label="First page">${iconSvgMarkup('skip-back')}</button><button id="prev-page-btn" type="button" class="btn" aria-label="Previous page">${iconSvgMarkup('chevron-left')}</button>
            <span id="page-indicator">Page 1 of 1</span>
            <button id="next-page-btn" type="button" class="btn" aria-label="Next page">${iconSvgMarkup('chevron-right')}</button><button id="last-page-btn" type="button" class="btn" aria-label="Last page">${iconSvgMarkup('skip-forward')}</button>
          </div>
        </div>
      </div>
    </div>`;
  document.body.insertAdjacentHTML('beforeend', modalHtml);
  document.getElementById('close-events-modal').onclick = closeEventsModal;
  document.getElementById('events-filter-camera').onchange = applyFilters;
  document.getElementById('events-filter-type').onchange = applyFilters;
  document.getElementById('events-filter-date').onchange = applyFilters;
  document.getElementById('events-per-page').onchange = changeEventsPerPage;
  document.getElementById('clear-all-events-btn').onclick = () => openClearEventsModal();
  document.getElementById('clear-filters-btn').onclick = clearFilters;
  document.getElementById('refresh-events-btn').onclick = refreshEventsList;
  document.getElementById('first-page-btn').onclick = goToFirstPage;
  document.getElementById('prev-page-btn').onclick = previousPage;
  document.getElementById('next-page-btn').onclick = nextPage;
  document.getElementById('last-page-btn').onclick = goToLastPage;
  const modal = document.getElementById('events-modal');
  modal.onclick = e => { if (e.target === modal) closeEventsModal(); };
}
function loadEventsList() { return requestEventList(true); }
function refreshEventsList() {
  currentPage = 1;
  return loadEventsList();
}
function populateFilterDropdowns() {
  const cameraSelect = document.getElementById('events-filter-camera');
  if (cameraSelect) {
    const cameraNames = [...new Set(allEvents.map(e => e.camera_name))].sort();
    cameraSelect.innerHTML = '<option value="">All Cameras</option>';
    cameraNames.forEach(name => { const option = document.createElement('option'); option.value = name; option.textContent = name; cameraSelect.appendChild(option); });
  }
  const typeSelect = document.getElementById('events-filter-type');
  if (typeSelect) {
    const eventTypes = [...new Set(allEvents.map(e => e.label))];
    typeSelect.innerHTML = '<option value="">All Types</option>';
    COMMON_EVENT_TYPES.forEach(type => { const option = document.createElement('option'); option.value = type; option.textContent = type; typeSelect.appendChild(option); });
    const customTypes = eventTypes.filter(t => !COMMON_EVENT_TYPES.includes(t));
    if (customTypes.length > 0) {
      const separator = document.createElement('option'); separator.disabled = true; separator.textContent = '──────────'; typeSelect.appendChild(separator);
      customTypes.sort().forEach(type => { const option = document.createElement('option'); option.value = type; option.textContent = type + ' (custom)'; typeSelect.appendChild(option); });
    }
  }
}
function applyFilters() {
  currentPage = 1;
  const cameraFilter = document.getElementById('events-filter-camera')?.value || '';
  const typeFilter = document.getElementById('events-filter-type')?.value || '';
  const dateFilter = document.getElementById('events-filter-date')?.value || '';
  filteredEvents = allEvents.filter(event => {
    if (cameraFilter && event.camera_name !== cameraFilter) return false;
    if (typeFilter && event.label !== typeFilter) return false;
    const date = new Date(event.start_time);
    if (dateFilter && (!Number.isFinite(date.getTime()) || localDateKey(date) !== dateFilter)) return false;
    return true;
  });
  renderPaginatedEvents();
}
function clearFilters() {
  document.getElementById('events-filter-camera').value = ''; document.getElementById('events-filter-type').value = ''; document.getElementById('events-filter-date').value = ''; currentPage = 1; applyFilters();
}
function changeEventsPerPage() {
  const selectValue = document.getElementById('events-per-page').value;
  eventsPerPage = selectValue === 'all' ? filteredEvents.length : parseInt(selectValue); currentPage = 1; renderPaginatedEvents();
}
function renderPaginatedEvents() {
  const totalEvents = filteredEvents.length;
  const totalPages = eventsPerPage > 0 ? Math.ceil(totalEvents / eventsPerPage) : 1;
  if (currentPage > totalPages && totalPages > 0) currentPage = totalPages;
  if (currentPage < 1) currentPage = 1;
  const startIndex = (currentPage - 1) * eventsPerPage;
  const endIndex = Math.min(startIndex + eventsPerPage, totalEvents);
  const countDiv = document.getElementById('events-count');
  if (countDiv) countDiv.textContent = totalEvents === 0 ? 'No events' : `${startIndex + 1} to ${endIndex} of ${totalEvents}`;
  renderEventsList(filteredEvents.slice(startIndex, endIndex)); updatePaginationControls(totalPages);
}
function updatePaginationControls(totalPages) {
  const pageIndicator = document.getElementById('page-indicator');
  if (pageIndicator) pageIndicator.textContent = `Page ${currentPage} of ${totalPages}`;
  const firstBtn = document.getElementById('first-page-btn'); const prevBtn = document.getElementById('prev-page-btn');
  const nextBtn = document.getElementById('next-page-btn'); const lastBtn = document.getElementById('last-page-btn');
  if (firstBtn) firstBtn.disabled = currentPage === 1;
  if (prevBtn) prevBtn.disabled = currentPage === 1;
  if (nextBtn) nextBtn.disabled = currentPage >= totalPages;
  if (lastBtn) lastBtn.disabled = currentPage >= totalPages;
  const paginationDiv = document.getElementById('events-pagination');
  if (paginationDiv) paginationDiv.style.display = totalPages <= 1 ? 'none' : 'flex';
}
function goToFirstPage() { currentPage = 1; renderPaginatedEvents(); }
function previousPage() { if (currentPage > 1) { currentPage--; renderPaginatedEvents(); } }
function nextPage() { const totalPages = Math.ceil(filteredEvents.length / eventsPerPage); if (currentPage < totalPages) { currentPage++; renderPaginatedEvents(); } }
function goToLastPage() { currentPage = Math.ceil(filteredEvents.length / eventsPerPage); renderPaginatedEvents(); }

// All dynamic values enter text nodes, never HTML or JavaScript source.
function eventTextElement(tag, text, css = '') {
  const node = document.createElement(tag);
  node.textContent = String(text ?? ''); node.style.cssText = css;
  return node;
}
// Known labels keep their own icon; any other label (MQTT labels are free text) gets the bell.
function eventIconName(label, fallback = 'bell') {
  if (typeof EVENT_ICONS !== 'undefined' && Object.prototype.hasOwnProperty.call(EVENT_ICONS, label) && iconKnown(EVENT_ICONS[label])) return EVENT_ICONS[label];
  return fallback;
}
// A fixed icon followed by text. The icon name is never dynamic text; the text goes in a text node.
function eventIconLine(tag, iconName, text, css = '') {
  const node = eventTextElement(tag, '', css);
  node.appendChild(iconElement(iconName));
  node.appendChild(eventTextElement('span', ' ' + String(text ?? '')));
  return node;
}
function eventSecondsText(value) { return String(Math.round(value * 10) / 10); }
// Declared lead-in only; never a measured duration. Anything absent or implausible is "not recorded".
function eventLeadInText(event) {
  const unrecorded = 'Lead-in: not recorded';
  const lead = event && typeof event === 'object' ? event.lead_in : null;
  if (!lead || typeof lead !== 'object') return unrecorded;
  const requested = lead.requested_seconds, declared = lead.declared_seconds, status = lead.status;
  const finite = value => typeof value === 'number' && Number.isFinite(value) && value >= 0;
  if (!finite(requested) || requested <= 0 || !finite(declared) || declared > requested) return unrecorded;
  if (status === 'none') return declared === 0 ? `Lead-in: none declared of ${eventSecondsText(requested)} s requested` : unrecorded;
  if ((status !== 'full' && status !== 'partial') || declared <= 0) return unrecorded;
  return `Lead-in: ${eventSecondsText(declared)} s declared of ${eventSecondsText(requested)} s requested (${status})`;
}
// Trigger time with date and the local time zone abbreviation (distinguishes the repeated DST hour).
// Only ISO 8601 timestamps are accepted: the server sends RFC 3339, and the browser's legacy date
// parser would otherwise turn arbitrary text into a plausible-looking date.
function eventTriggerTimeText(startTime) {
  if (typeof startTime !== 'string' || !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}/.test(startTime)) return 'unknown time';
  const date = new Date(startTime);
  if (!Number.isFinite(date.getTime())) return 'unknown time';
  return date.toLocaleString(undefined, {year:'numeric',month:'short',day:'numeric',hour:'2-digit',minute:'2-digit',second:'2-digit',timeZoneName:'short'});
}
function renderEventsList(events) {
  const listDiv = document.getElementById('events-list');
  if (!listDiv) return;
  listDiv.replaceChildren();
  if (!events || events.length === 0) {
    const empty = eventTextElement('p', 'No events to display'); empty.className = 'empty-note';
    listDiv.appendChild(empty); return;
  }
  const table = document.createElement('table'); table.className = 'data-table event-table';
  const head = document.createElement('thead'), headRow = document.createElement('tr'), rows = document.createElement('tbody');
  ['Event', 'Camera', 'Time', 'Length', ''].forEach(text => headRow.appendChild(eventTextElement('th', text)));
  head.appendChild(headRow); table.appendChild(head); table.appendChild(rows);
  const cell = (row, content, className = '') => {
    const td = document.createElement('td'); td.className = className;
    if (typeof content === 'string') td.textContent = content; else td.appendChild(content);
    row.appendChild(td);
  };
  events.forEach(event => {
    const cameraName = String(event.camera_name ?? ''), startTimeStr = String(event.start_time ?? '');
    const row = document.createElement('tr');
    const type = eventIconLine('div', eventIconName(event.label), event.label || 'Event'); type.className = 'event-type';
    cell(row, type); cell(row, cameraName);
    const startTime = new Date(event.start_time);
    cell(row, Number.isFinite(startTime.getTime()) ? startTime.toLocaleString() : 'Unknown time', 'number');
    cell(row, `${event.duration_seconds || event.duration || 0} s`, 'number');
    const button = eventIconLine('button', 'monitor-play', 'View');
    button.type = 'button'; button.className = 'btn btn-small';
    button.addEventListener('click', () => seekToEvent(cameraName, startTimeStr));
    cell(row, button, 'event-action'); rows.appendChild(row);
  });
  listDiv.appendChild(table);
}
function seekToEvent(cameraName, startTimeStr) {
  return navigateToEvent(cameraName, startTimeStr);
}
