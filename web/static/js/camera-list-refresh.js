// Keeps the camera list in the camera settings dialog current while it is open, so a change made
// elsewhere (Home Assistant over ESPHome, MQTT, the HTTP API) shows up without closing the dialog.
// The list is redrawn only when the server's HTML changed and nothing in the list is being used.
const CAMERA_REFRESH_URL = '/api/cameras';
const CAMERA_REFRESH_MS = 3000;
const CAMERA_REFRESH_MODAL_ID = 'camera-settings-modal';
const CAMERA_REFRESH_LIST_ID = 'modal-camera-list';
const CAMERA_REFRESH_PAGE_PATTERN = /<(?:!doctype|html|head|body)\b/i;
let cameraRefreshStarted = false;
let cameraRefreshText = null;
let cameraRefreshApplied = null;

// True while a redraw would disturb the user: hidden tab, a Start or Stop still running, typing in the list, a number of
// days that is not saved yet, an open row menu, an armed confirmation, a mouse button held down (a redraw then would lose the click), a drag in progress, or selected text inside the list.
function cameraListBusy(list) {
    if (document.hidden || document.visibilityState === 'hidden') return true;
    if (typeof recordingControlPending !== 'undefined' && recordingControlPending.size) return true;
    const active = document.activeElement;
    if (active && list.contains(active) && active.type !== 'checkbox' && /^(INPUT|TEXTAREA|SELECT)$/.test(active.tagName || '')) return true;
    if (list.querySelector('.confirm, :active, .dragging, .drag-over, .changed, details[open]')) return true;
    if (typeof window !== 'undefined' && window && typeof window.getSelection === 'function') {
        const selection = window.getSelection();
        if (selection && !selection.isCollapsed && selection.anchorNode && list.contains(selection.anchorNode)) return true;
    }
    return false;
}

async function refreshCameraList() {
    const modal = document.getElementById(CAMERA_REFRESH_MODAL_ID);
    const list = document.getElementById(CAMERA_REFRESH_LIST_ID);
    if (!modal || !list || !modal.classList.contains('active') || cameraListBusy(list)) return;
    const before = list.innerHTML;
    let text;
    try {
        const response = await fetch(CAMERA_REFRESH_URL, { credentials: 'same-origin', cache: 'no-store' });
        if (!response.ok) return;
        text = await response.text();
    } catch (_) {
        return;
    }
    if (typeof text !== 'string' || !text.trim() || CAMERA_REFRESH_PAGE_PATTERN.test(text)) return;
    if (!modal.classList.contains('active')) return;
    // Something else redrew the list while this request ran; its result is newer than this reply.
    if (list.innerHTML !== before) { cameraRefreshText = null; return; }
    if (cameraListBusy(list)) return;
    if (text === cameraRefreshText && list.innerHTML === cameraRefreshApplied) return;
    drawCameraList(list, text);
    cameraRefreshText = text;
    cameraRefreshApplied = list.innerHTML;
}

// One request at a time: the next check is scheduled after the previous one finished.
function scheduleCameraListRefresh() {
    setTimeout(async () => {
        try { await refreshCameraList(); } catch (error) { console.error('Camera list refresh failed:', error); }
        scheduleCameraListRefresh();
    }, CAMERA_REFRESH_MS);
}

function startCameraListRefresh() {
    if (cameraRefreshStarted) return;
    cameraRefreshStarted = true;
    scheduleCameraListRefresh();
}

if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', startCameraListRefresh);
else startCameraListRefresh();
