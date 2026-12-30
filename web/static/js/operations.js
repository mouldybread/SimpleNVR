// The bar at the top: long-running work on the server and how it ended. Any open page shows
// it, also after a reload, because the server keeps the state (/api/operations).
//
// It asks once when the page opens or becomes visible again, and every second only while
// something is running or a request was just sent.
const OPERATIONS_MS = 1000;
const OPERATIONS_START_MS = 5000; // how long to look for an operation that was just requested
const OPERATIONS_DONE_MS = 10000; // how long a success stays; problems stay until closed
let operationsTimer = null;
let operationsWatchUntil = 0;
let operationsLoading = false;
const OPERATIONS_SEEN_KEY = 'simplenvr-operations-seen';
// The server lists finished operations for ten minutes. What this browser has already shown or closed is
// remembered, so a reload shows only outcomes that are new.
const operationsClosed = new Set(readSeenOperations());
const operationsSeenDone = new Set();
let operationsRunning = new Set();

function readSeenOperations() {
    try {
        const ids = JSON.parse(localStorage.getItem(OPERATIONS_SEEN_KEY));
        return Array.isArray(ids) ? ids : [];
    } catch (_) { return []; }
}

function rememberOperation(id) {
    try { localStorage.setItem(OPERATIONS_SEEN_KEY, JSON.stringify([...readSeenOperations().filter(seen => seen !== id), id].slice(-50))); }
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
    if (list) {
        renderOperations(list);
        reloadAfterOperations(list);
    }
    const running = list ? list.some(op => op.state === 'running') : document.querySelector('.operation.running') !== null;
    if (!document.hidden && (running || Date.now() < operationsWatchUntil)) {
        operationsTimer = setTimeout(refreshOperations, OPERATIONS_MS);
    }
}

// Every open page updates when an operation ends, not only the one that started it.
function reloadAfterOperations(list) {
    const running = new Set(list.filter(op => op.state === 'running').map(op => op.id));
    const ended = [...operationsRunning].some(id => !running.has(id));
    operationsRunning = running;
    if (ended && typeof reloadCameraListsOnce === 'function') reloadCameraListsOnce();
}

function closeOperation(id) {
    operationsClosed.add(id);
    rememberOperation(id);
    const bar = document.getElementById('operations-bar');
    for (const row of [...bar.children]) if (row.dataset.id === id) row.remove();
    bar.hidden = bar.children.length === 0;
}

function renderOperations(list) {
    const bar = document.getElementById('operations-bar');
    if (!bar) return;
    // A newer operation takes the place of earlier successes. Problems stay until closed.
    for (const op of list.slice(0, -1)) if (op.state === 'done') operationsClosed.add(op.id);
    const shown = list.filter(op => !operationsClosed.has(op.id));
    bar.replaceChildren(...shown.map(operationRow));
    bar.hidden = shown.length === 0;
    if (document.hidden) return; // nobody has seen it yet
    for (const op of shown) {
        if (op.state !== 'done' || operationsSeenDone.has(op.id)) continue;
        operationsSeenDone.add(op.id);
        rememberOperation(op.id);
        setTimeout(() => closeOperation(op.id), OPERATIONS_DONE_MS);
    }
}

function operationRow(op) {
    const row = document.createElement('div');
    row.className = `operation ${['running', 'done', 'warning', 'error'].includes(op.state) ? op.state : 'running'}`;
    row.dataset.id = op.id;
    const text = document.createElement('div');
    text.className = 'operation-text';
    const title = document.createElement('span');
    title.className = 'operation-title';
    title.textContent = op.total > 1 && op.state === 'running' ? `${op.title} (${Math.min(op.done + 1, op.total)} of ${op.total})` : op.title;
    const detail = document.createElement('span');
    detail.className = 'operation-detail';
    detail.textContent = op.detail;
    text.append(title, detail);
    row.append(text);
    if (op.state === 'running') {
        const progress = document.createElement('progress');
        progress.setAttribute('aria-label', op.title);
        // Moving without a value until the first part is done, so a long one does not look stuck.
        if (op.total > 1 && op.done > 0) {
            progress.max = op.total;
            progress.value = op.done;
        }
        row.append(progress);
    } else {
        const close = document.createElement('button');
        close.type = 'button';
        close.className = 'operation-close';
        close.setAttribute('aria-label', 'Close');
        close.textContent = '×';
        close.addEventListener('click', () => closeOperation(op.id));
        text.append(close);
    }
    return row;
}

document.addEventListener('visibilitychange', () => { if (!document.hidden) refreshOperations(); });
document.addEventListener('DOMContentLoaded', refreshOperations);
