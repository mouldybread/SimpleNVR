// Long-running work on the server and how it ended, shown with the other notifications. Any open page shows it, also
// after a reload, because the server keeps the state (/api/operations).
//
// It asks once when the page opens or becomes visible again, and every second only while
// something is running or a request was just sent.
const OPERATIONS_MS = 1000;
const OPERATIONS_START_MS = 5000; // how long to look for an operation that was just requested
const OPERATIONS_SEEN_KEY = 'simplenvr-operations-seen';
let operationsTimer = null;
let operationsWatchUntil = 0;
let operationsLoading = false;
let operationsFirst = true;
let operationsRunning = new Set();
// The server lists finished operations for ten minutes. What this browser has already shown is remembered, so a
// reload shows only outcomes that are new. A problem that is still open is kept by notifications.js.
let operationsSeen = [];

function seenOperations() {
    try {
        const ids = JSON.parse(localStorage.getItem(OPERATIONS_SEEN_KEY));
        return new Set([...operationsSeen, ...(Array.isArray(ids) ? ids : [])]);
    } catch (_) { return new Set(operationsSeen); }
}

function rememberOperation(id) {
    const seen = seenOperations();
    seen.delete(id);
    operationsSeen = [...seen, id].slice(-50);
    try { localStorage.setItem(OPERATIONS_SEEN_KEY, JSON.stringify(operationsSeen)); }
    catch (_) { /* without storage it only holds until the page is reloaded */ }
}

function watchOperations() {
    operationsWatchUntil = Date.now() + OPERATIONS_START_MS;
    refreshOperations();
}

async function refreshOperations() {
    if (operationsLoading) return;
    operationsLoading = true;
    clearTimeout(operationsTimer);
    operationsTimer = null;
    let list = null;
    try {
        const response = await fetch('/api/operations', {
            headers: { 'X-SimpleNVR-Background': '1' }, credentials: 'same-origin', cache: 'no-store'
        });
        const data = response.ok ? await response.json() : null;
        if (Array.isArray(data?.operations)) list = data.operations;
    } catch (_) { /* tried again below while something is running */ }
    operationsLoading = false;
    if (list) showOperations(list);
    if (!document.hidden && (operationsRunning.size || Date.now() < operationsWatchUntil)) {
        operationsTimer = setTimeout(refreshOperations, OPERATIONS_MS);
    }
}

function showOperations(list) {
    const seen = seenOperations(), before = operationsRunning;
    operationsRunning = new Set(list.filter(op => op.state === 'running').map(op => op.id));
    list.forEach((op, index) => {
        const id = 'op-' + op.id, followed = before.has(op.id);
        if (op.state === 'running') {
            const several = op.total > 1;
            putNotice({ id, level: 'running', title: several ? `${op.title} (${Math.min(op.done + 1, op.total)} of ${op.total})` : op.title, detail: op.detail,
                progress: several && op.done > 0 ? { max: op.total, value: op.done } : null });
            return;
        }
        if (seen.has(op.id) && !followed) return;
        // A page that has just been opened shows the problems, and of the successes only the newest.
        const old = operationsFirst && op.state === 'done' && index < list.length - 1;
        if (!old) putNotice({ id, level: { warning: 'warning', error: 'error' }[op.state] || 'success', title: op.title, detail: op.detail });
        if (old || !document.hidden) rememberOperation(op.id); // otherwise nobody has seen it yet
    });
    operationsFirst = false;
    // Every open page updates when an operation ends, not only the one that started it.
    const ended = [...before].filter(id => !operationsRunning.has(id));
    for (const id of ended) if (!list.some(op => op.id === id)) removeNotice('op-' + id); // its own request reported the outcome
    if (ended.length && typeof reloadCameraListsOnce === 'function') reloadCameraListsOnce();
}

document.addEventListener('visibilitychange', () => { if (!document.hidden) refreshOperations(); });
document.addEventListener('DOMContentLoaded', refreshOperations);
