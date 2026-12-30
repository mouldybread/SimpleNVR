// All messages of the page, in one list under the bell. A new one drops down by itself for a few seconds.
// Warnings and errors stay in the list until they are dismissed, also after a reload (localStorage). The others make
// room for newer ones. operations.js adds the long-running work of the server.
const NOTICE_SHOW_MS = { success: 4000, info: 4000, hint: 4000, running: 4000, warning: 7000, error: 10000 };
const NOTICE_LEAVE_MS = 2000; // how long the drop-down stays after the pointer has left it
const NOTICE_KEEP = 10; // messages that need no attention
const NOTICE_KEEP_PROBLEMS = 50;
const NOTICE_STORAGE_KEY = 'simplenvr-notices';
let notices = readStoredNotices(); // newest first
let noticeMode = 'closed'; // or 'new' (only what has just arrived) or 'all' (opened with the bell)
let noticeNew = new Set();
let noticeTimer = null, noticeCloseAt = 0, noticePointerInside = false, noticeNextId = 0;
const noticeRows = new Map();

function showSuccess(message) { addMessage('success', message); }
function showInfo(message) { addMessage('info', message); }
// Something to do first, not a failure: it needs no dismissing.
function showHint(message) { addMessage('hint', message); }
function showWarning(message) { addMessage('warning', message); }
function showError(message) { addMessage('error', message); }

function noticeIsProblem(notice) { return notice.level === 'warning' || notice.level === 'error'; }

function readStoredNotices() {
    try {
        const list = JSON.parse(localStorage.getItem(NOTICE_STORAGE_KEY));
        return (Array.isArray(list) ? list : []).filter(item => item && typeof item.id === 'string' && noticeIsProblem(item) && Number.isFinite(item.time))
            .map(({ id, level, title, detail, time, count }) => ({ id, level, title: String(title), detail: String(detail ?? ''), time, count: count > 1 ? count : 1 }));
    } catch (_) { return []; }
}

function storeNotices() {
    try { localStorage.setItem(NOTICE_STORAGE_KEY, JSON.stringify(notices.filter(noticeIsProblem))); }
    catch (_) { /* without storage they last until the page is reloaded */ }
}

// The same message again counts up instead of filling the list.
function addMessage(level, message) {
    const title = String(message), same = notices.find(item => item.level === level && item.title === title && !item.detail);
    putNotice({ id: same ? same.id : `m${Date.now()}-${++noticeNextId}`, level, title, detail: '', count: (same ? same.count : 0) + 1 });
}

function findNotice(id) { return notices.find(item => item.id === id); }

// Adds a notice, or changes the one with that id. It drops down when it is new, happened again or changed its level.
function putNotice({ id, level, title, detail = '', count = 1, progress = null }) {
    const known = findNotice(id), arrived = !known || known.level !== level || known.count !== count;
    const notice = { id, level, title, detail, count, progress, time: arrived ? Date.now() : known.time };
    if (arrived) notices = [notice, ...notices.filter(item => item !== known)];
    else notices[notices.indexOf(known)] = notice;
    let others = 0, problems = 0;
    notices = notices.filter(item => item.level === 'running' || (noticeIsProblem(item) ? ++problems <= NOTICE_KEEP_PROBLEMS : ++others <= NOTICE_KEEP));
    if (arrived) { storeNotices(); announceNotice(notice); }
    renderNotices();
}

function removeNotice(id) {
    if (!findNotice(id)) return;
    notices = notices.filter(item => item.id !== id);
    storeNotices(); renderNotices();
}

// Running work stays: it is not a message that has been read, and it goes on.
function dismissAllNotices() {
    notices = notices.filter(item => item.level === 'running');
    storeNotices(); renderNotices();
}

function announceNotice(notice) {
    const live = document.getElementById('notice-live');
    if (live) live.textContent = [notice.title, notice.detail].filter(Boolean).join('. ');
    if (noticeMode === 'all') return;
    if (noticeMode === 'closed') noticeNew.clear();
    noticeNew.add(notice.id);
    setNoticeMode('new');
    noticeCloseAt = Math.max(noticeCloseAt, Date.now() + NOTICE_SHOW_MS[notice.level]);
    scheduleNoticeClose();
}

// The time does not run while nobody can see the page or while the pointer is on the drop-down.
function scheduleNoticeClose() {
    clearTimeout(noticeTimer);
    if (noticeMode !== 'new' || document.hidden || noticePointerInside) return;
    noticeTimer = setTimeout(() => setNoticeMode('closed'), Math.max(0, noticeCloseAt - Date.now()));
}

function setNoticeMode(mode) {
    noticeMode = mode;
    if (mode !== 'new') { clearTimeout(noticeTimer); noticeCloseAt = 0; noticePointerInside = false; }
    const panel = document.getElementById('notice-panel');
    if (!panel) return;
    panel.hidden = mode === 'closed';
    panel.classList.toggle('only-new', mode === 'new');
    document.getElementById('notice-btn').setAttribute('aria-expanded', String(mode === 'all'));
    if (mode !== 'closed') placeNoticePanel();
    renderNotices();
}

function toggleNotices() {
    setNoticeMode(noticeMode === 'all' ? 'closed' : 'all');
    if (noticeMode === 'all') document.getElementById('notice-panel').focus({ preventScroll: true });
}

// Under the bell, whose place depends on the window width and, on a phone, on how far the page is scrolled.
function placeNoticePanel() {
    if (noticeMode === 'closed') return;
    const bell = document.getElementById('notice-btn').getBoundingClientRect(), width = document.getElementById('notice-panel').offsetWidth;
    const left = Math.max(12, Math.min(window.innerWidth - width - 12, bell.right + 40 - width));
    document.documentElement.style.setProperty('--notice-top', Math.round(Math.max(10, bell.bottom + 10)) + 'px');
    document.documentElement.style.setProperty('--notice-left', Math.round(left) + 'px');
}

function noticeTime(notice) {
    const time = new Date(notice.time), two = number => String(number).padStart(2, '0');
    const clock = `${two(time.getHours())}:${two(time.getMinutes())}`;
    const today = time.toDateString() === new Date().toDateString();
    const when = today ? clock : `${time.getFullYear()}-${two(time.getMonth() + 1)}-${two(time.getDate())} ${clock}`;
    return notice.count > 1 ? `${notice.count} times, last at ${when}` : when;
}

function noticeRow(id) {
    const row = document.createElement('li'), title = document.createElement('span'), detail = document.createElement('span');
    title.className = 'notice-title'; detail.className = 'notice-detail';
    const dismiss = document.createElement('button');
    dismiss.type = 'button'; dismiss.className = 'notice-dismiss'; dismiss.textContent = '×';
    dismiss.addEventListener('click', () => removeNotice(id));
    const progress = document.createElement('progress');
    row.append(title, dismiss, detail, progress);
    return { row, title, detail, dismiss, progress };
}

// Rows are kept and changed in place, so a click or the keyboard focus is not lost while the work goes on.
function renderNotices() {
    const list = document.getElementById('notice-list');
    if (!list) return;
    for (const [id, parts] of noticeRows) if (!findNotice(id)) { parts.row.remove(); noticeRows.delete(id); noticeNew.delete(id); }
    notices.forEach((notice, index) => {
        if (!noticeRows.has(notice.id)) noticeRows.set(notice.id, noticeRow(notice.id));
        const { row, title, detail, dismiss, progress } = noticeRows.get(notice.id);
        row.className = `notice notice-${notice.level}` + (noticeNew.has(notice.id) ? ' new' : '');
        const texts = [[title, notice.title], [detail, [notice.detail, notice.level === 'running' ? '' : noticeTime(notice)].filter(Boolean).join(' · ')]];
        for (const [node, text] of texts) if (node.textContent !== text) node.textContent = text;
        dismiss.hidden = !noticeIsProblem(notice);
        dismiss.setAttribute('aria-label', 'Dismiss: ' + notice.title);
        progress.hidden = notice.level !== 'running';
        progress.setAttribute('aria-label', notice.title);
        // Moving without a value until the first part is done, so a long one does not look stuck.
        if (notice.progress) { progress.max = notice.progress.max; progress.value = notice.progress.value; }
        else progress.removeAttribute('value');
        if (list.children[index] !== row) list.insertBefore(row, list.children[index] || null);
    });
    document.getElementById('notice-empty').hidden = notices.length > 0;
    document.getElementById('notice-dismiss-all').hidden = !notices.some(item => item.level !== 'running');
    if (noticeMode === 'new' && !noticeNew.size) { setNoticeMode('closed'); return; }

    const problems = notices.filter(noticeIsProblem), worst = level => notices.some(item => item.level === level);
    const level = worst('error') ? 'error' : worst('warning') ? 'warning' : worst('running') ? 'running' : '';
    const bell = document.getElementById('notice-btn'), badge = document.getElementById('notice-count');
    bell.setAttribute('data-level', level);
    bell.setAttribute('aria-label', 'Notifications' + (problems.length ? `, ${problems.length} to read` : ''));
    badge.hidden = !level;
    badge.textContent = problems.length ? String(problems.length) : '';
    // The drop-down glows in the colour of the worst message it shows.
    const shown = noticeMode === 'new' ? notices.filter(item => noticeNew.has(item.id)) : notices;
    document.getElementById('notice-panel').setAttribute('data-level', ['error', 'warning', 'hint'].find(name => shown.some(item => item.level === name)) || '');
}

document.addEventListener('DOMContentLoaded', () => {
    const panel = document.getElementById('notice-panel');
    if (!panel) return;
    panel.addEventListener('pointerenter', () => { noticePointerInside = true; clearTimeout(noticeTimer); });
    panel.addEventListener('pointerleave', () => { noticePointerInside = false; noticeCloseAt = Math.max(noticeCloseAt, Date.now() + NOTICE_LEAVE_MS); scheduleNoticeClose(); });
    window.addEventListener('scroll', placeNoticePanel, { passive: true });
    window.addEventListener('resize', placeNoticePanel);
    // Another tab dismissed or added something.
    window.addEventListener('storage', event => {
        if (event.key !== NOTICE_STORAGE_KEY) return;
        const stored = readStoredNotices(), ids = new Set(stored.map(item => item.id));
        const rest = notices.filter(item => !noticeIsProblem(item) && !ids.has(item.id));
        notices = [...stored, ...rest].sort((a, b) => b.time - a.time);
        renderNotices();
    });
    renderNotices();
});
document.addEventListener('visibilitychange', () => {
    if (document.hidden || noticeMode !== 'new') { clearTimeout(noticeTimer); return; }
    noticeCloseAt = Math.max(noticeCloseAt, Date.now() + NOTICE_SHOW_MS.success); // it may have arrived while nobody was looking
    scheduleNoticeClose();
});
document.addEventListener('click', event => {
    if (noticeMode !== 'all') return;
    const path = event.composedPath();
    if (!path.includes(document.getElementById('notice-panel')) && !path.includes(document.getElementById('notice-btn'))) setNoticeMode('closed');
});
// Before the listeners of the dialogs, so one press closes one thing.
document.addEventListener('keydown', event => {
    if (event.key !== 'Escape' || noticeMode !== 'all') return;
    event.preventDefault(); event.stopPropagation();
    setNoticeMode('closed'); document.getElementById('notice-btn').focus();
}, true);
