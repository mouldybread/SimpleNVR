// Camera management functionality

// State
let removeConfirmTimers = {};
let orphanedCleanupConfirmed = false;
let orphanedCleanupTimer = null;
let orphanedCleanupButton = null;
let orphanedCleanupPending = false;
let orphanedCleanupDeadline = 0;
let orphanedCleanupVersion = 0;
let deleteCamerasCode = '';
let deleteCamerasConfirmCount = 0;
let deleteCamerasPending = false;
let deleteCamerasVersion = 0;
let deleteCamerasTimer = null;
let deleteCamerasDeadline = 0;

// Load cameras on page load
document.addEventListener('DOMContentLoaded', () => {
    loadCameraList();
    setupForms();
    setupDeleteCamerasModal();
});

// Load cameras into the list
function loadCameraList() {
    fetch('/api/cameras')
        .then(response => {
            if (!response.ok) {
                throw new Error('Failed to load cameras');
            }
            return response.text();
        })
        .then(html => {
            const cameraList = document.getElementById('camera-list');
            if (cameraList) {
                cameraList.innerHTML = html;
                if (typeof updateSectionHeight === 'function') {
                    updateSectionHeight('cameras-content');
                }
            }
        })
        .catch(error => {
            console.error('Error loading cameras:', error);
            const cameraList = document.getElementById('camera-list');
            if (cameraList) {
                cameraList.innerHTML = '<p style="color: var(--danger);">Failed to load cameras. Please refresh.</p>';
            }
        });
}

// Setup form handlers
function setupForms() {
    const addForm = document.getElementById('add-camera-form');
    if (addForm) {
        addForm.onsubmit = (e) => {
            e.preventDefault();
            const formData = new FormData(addForm);
            
            fetch('/api/cameras/add', {
                method: 'POST',
                body: formData
            })
            .then(response => {
                if (!response.ok) throw new Error('Failed to add camera');
                return response.text();
            })
            .then(html => {
                setCameraLists(html);
                
                // Reload timeline camera selector and select the new camera when there is room
                if (typeof loadTimelineCameras === 'function') {
                    loadTimelineCameras({ selectNew: true });
                }
                
                addForm.reset();
                showSuccess('Camera added successfully');
            })
            .catch(error => {
                console.error('Error adding camera:', error);
                showError('Failed to add camera: ' + error.message);
            });
        };
    }
    
    const go2rtcForm = document.getElementById('go2rtc-form');
    if (go2rtcForm) {
        go2rtcForm.onsubmit = (e) => {
            e.preventDefault();
            const formData = new FormData(go2rtcForm);
            
            fetch('/api/go2rtc/scan', {
                method: 'POST',
                body: formData
            })
            .then(response => {
                if (!response.ok) throw new Error('Failed to scan go2rtc');
                return response.text();
            })
            .then(html => {
                setCameraLists(html);
                
                // Reload timeline camera selector and select the new cameras when there is room
                if (typeof loadTimelineCameras === 'function') {
                    loadTimelineCameras({ selectNew: true });
                }
                
                showSuccess('Go2RTC streams imported successfully');
            })
            .catch(error => {
                console.error('Error scanning go2rtc:', error);
                showError('Failed to scan go2rtc streams: ' + error.message);
            });
        };
    }
}


// Setup delete all cameras modal
function setupDeleteCamerasModal() {
    const input = document.getElementById('delete-cameras-code-input');
    if (input) input.oninput = updateCameraRemovalInput;
    const modal = document.getElementById('delete-cameras-modal');
    if (modal) modal.onclick = e => { if (e.target === modal) closeDeleteAllCamerasModal(); };
}

// Changes of one or several cameras: start, stop, recording mode, days to keep. The server makes one change at a time and
// answers only when the recorder has actually started or stopped, which can take several seconds. The button that was used
// shows that until then. The map survives a redraw of the list, and camera-list-refresh.js leaves the list alone while it
// is not empty.
const recordingControlPending = new Map(); // camera id -> {control, text}
let cameraChangeNumber = 0;

function cameraRows(cameraId) {
    return ['camera-list', 'modal-camera-list'].flatMap(id => {
        const list = document.getElementById(id);
        const row = list && [...list.querySelectorAll('.camera-box')].find(item => item.dataset.cameraId === cameraId);
        return row ? [row] : [];
    });
}
function showRecordingControlPending() {
    recordingControlPending.forEach(({ control, text }, cameraId) => {
        for (const row of cameraRows(cameraId)) {
            const button = row.querySelector(control);
            if (!button) continue;
            if (!button.dataset.label) button.dataset.label = button.textContent;
            button.disabled = true;
            button.textContent = text;
        }
    });
}
function restoreRecordingControl(cameraId, control) {
    for (const row of cameraRows(cameraId)) {
        const button = row.querySelector(control);
        if (!button?.dataset.label) continue;
        button.disabled = false;
        button.textContent = button.dataset.label;
        delete button.dataset.label;
    }
}

// change: {url, data, control, pending, title, done, failed}. Cameras are changed one after the other; one that fails does not stop
// the rest.
// Reject synchronously so the caller can keep an unsent retention edit.
function changeCameras(ids, change) {
    if (!ids.length) return false;
    const busy = ids.find(id => recordingControlPending.has(id));
    if (busy !== undefined) {
        // A repeated click on the same disabled Start/Stop button already has feedback.
        if (ids.length > 1 || change.control !== START_STOP || recordingControlPending.get(busy).text !== change.pending) {
            showError('A camera change is still in progress. No new changes were sent. Wait for it to finish and try again.');
        }
        return false;
    }
    return runCameraChanges(ids, change);
}
async function runCameraChanges(ids, change) {
    const several = ids.length > 1, notice = 'cameras-' + ++cameraChangeNumber, failures = [];
    for (const id of ids) recordingControlPending.set(id, { control: change.control, text: change.pending });
    showRecordingControlPending();
    for (const [index, id] of ids.entries()) {
        if (several) putNotice({ id: notice, level: 'running', title: `${change.title} (${index + 1} of ${ids.length})`, progress: { max: ids.length, value: index } });
        try {
            const response = await fetch(change.url, {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ id, ...change.data })
            });
            if (!response.ok) throw new Error(`HTTP ${response.status}`);
            const html = await response.text();
            recordingControlPending.delete(id);
            setCameraLists(html);
            showRecordingControlPending();
        } catch (error) {
            console.error(change.failed, error);
            failures.push({ id, reason: error.message });
            recordingControlPending.delete(id);
            restoreRecordingControl(id, change.control);
        }
    }
    const count = ids.length - failures.length;
    if (!several) {
        if (failures.length) showError(`${change.failed}: ${failures[0].reason}`);
        else showSuccess(change.done);
        return;
    }
    const name = id => cameraRows(id)[0]?.querySelector('.camera-title')?.textContent.trim() || id;
    if (failures.length) putNotice({ id: notice, level: 'error', title: `${change.failed} for ${failures.length} of ${ids.length} cameras`, detail: failures.map(item => `${name(item.id)}: ${item.reason}`).join('. ') });
    else putNotice({ id: notice, level: 'success', title: `${change.done} (${count} ${count === 1 ? 'camera' : 'cameras'})` });
}

const START_STOP = '.btn-start, .btn-stop';
function startRecording(...cameraIds) {
    return changeCameras(cameraIds, { url: '/api/record/start', control: START_STOP, pending: 'Starting...', title: 'Starting recording', done: 'Recording enabled; footage capture is not yet verified.', failed: 'Failed to start recording' });
}
function stopRecording(...cameraIds) {
    return changeCameras(cameraIds, { url: '/api/record/stop', control: START_STOP, pending: 'Stopping...', title: 'Stopping recording', done: 'Recording stopped', failed: 'Failed to stop recording' });
}
function changeRecordingMode(mode, ...cameraIds) {
    return changeCameras(cameraIds, { url: '/api/cameras/update-mode', data: { mode }, control: '.btn-mode span', pending: 'Changing...', title: 'Changing the recording mode', done: 'Recording mode changed', failed: 'Failed to change the recording mode' });
}
function changeRetention(days, ...cameraIds) {
    return changeCameras(cameraIds, { url: '/api/cameras/update-retention', data: { retention_days: days }, control: '.btn-update', pending: 'Saving...', title: 'Changing how long recordings are kept', done: 'Days to keep changed', failed: 'Failed to change the days to keep' });
}

// Sends a removal and shows the camera list afterwards, also when the removal failed: some
// cameras may be gone by then. The notifications (operations.js) report the outcome.
async function requestCameraRemoval(url, body) {
    let response = null;
    const request = fetch(url, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
        redirect: 'error'
    });
    watchOperations();
    try {
        response = await request;
    } catch (error) {
        console.error('Camera removal request failed:', error);
    }
    if (!response) {
        showError('SimpleNVR did not answer. The removal may still be running; the notifications show it when the connection is back.');
    } else if (!response.headers.get('X-SimpleNVR-Operation')) {
        showError(`The removal was not confirmed (HTTP ${response.status}). If it is still running, the notifications show it.`);
    }
    watchOperations();
    await reloadCameraLists();
}

let cameraListsReloadedAt = 0;

// For the end of an operation: the page that started it has usually just reloaded.
function reloadCameraListsOnce() {
    if (Date.now() - cameraListsReloadedAt > 3000) reloadCameraLists();
}

async function reloadCameraLists() {
    cameraListsReloadedAt = Date.now();
    try {
        const response = await fetch('/api/cameras', { credentials: 'same-origin', cache: 'no-store' });
        if (!response.ok) throw new Error(`HTTP ${response.status}`);
        const html = await response.text();
        if (!html.trim() || /<(?:!doctype|html|head|body)\b/i.test(html)) throw new Error('Expected a camera-list fragment');
        setCameraLists(html);
        if (typeof loadTimelineCameras === 'function') await loadTimelineCameras();
    } catch (error) {
        console.error('Camera list refresh failed:', error);
        showWarning('The camera list could not be refreshed. Reload the page to see it.');
    }
}

// Two clicks for actions that delete something. The second click must come within three seconds.
function confirmByButton(button, key, label, run) {
    const reset = () => {
        clearTimeout(removeConfirmTimers[key]);
        delete removeConfirmTimers[key];
        button.textContent = label;
        button.classList.remove('confirm');
    };
    if (removeConfirmTimers[key]) { reset(); run(); return; }
    button.textContent = 'Click Again to Confirm';
    button.classList.add('confirm');
    removeConfirmTimers[key] = setTimeout(reset, 3000);
}

function removeCamera(cameraId) {
    confirmByButton(event.target, cameraId, 'Remove', () => requestCameraRemoval('/api/cameras/delete', { id: cameraId }));
}

function clearCameraEvents(cameraName) {
    confirmByButton(event.target, 'events:' + cameraName, 'Clear Events', () => requestCameraEventsClear(cameraName));
}

function requestCameraEventsClear(cameraName) {
    fetch('/api/events/clear-camera', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ camera_name: cameraName })
    })
    .then(response => response.json())
    .then(data => {
        if (data.success) {
            showSuccess(`Successfully deleted ${data.count} event(s) for ${cameraName}`);
        } else {
            showError('Failed to clear events: ' + (data.error || 'Unknown error'));
        }
    })
    .catch(error => {
        console.error('Error clearing events:', error);
        showError('Failed to clear events');
    });
}

// Bulk camera removal: UI confirmation is consumed per request, not deletion authority.
function disarmCameraRemoval() {
    deleteCamerasVersion++;
    if (deleteCamerasTimer !== null) clearTimeout(deleteCamerasTimer);
    deleteCamerasTimer = null;
    deleteCamerasDeadline = 0;
    deleteCamerasConfirmCount = 0;
}
function resetCameraRemovalConfirmation() {
    disarmCameraRemoval();
    deleteCamerasCode = '';
    const input = document.getElementById('delete-cameras-code-input');
    if (input) { input.value = ''; input.disabled = deleteCamerasPending; }
    const code = document.getElementById('delete-cameras-code');
    if (code) {
        code.textContent = deleteCamerasPending
            ? 'Deleting. This can take a few minutes. You can close this dialog.'
            : 'Reopen this dialog to confirm another attempt';
        code.classList.add('confirm-status');
    }
    const btn = document.getElementById('delete-cameras-btn');
    if (btn) { btn.disabled = true; btn.textContent = 'Confirm'; btn.classList.remove('confirm'); if (deleteCamerasPending) btn.textContent = 'Deleting...'; }
}
function cameraRemovalCodeValid() {
    const modal = document.getElementById('delete-cameras-modal');
    const input = document.getElementById('delete-cameras-code-input');
    const code = document.getElementById('delete-cameras-code');
    return !deleteCamerasPending && /^[0-9]{4}$/.test(deleteCamerasCode) &&
        modal?.classList.contains('active') && input?.value === deleteCamerasCode &&
        code?.textContent === deleteCamerasCode && !!document.getElementById('delete-cameras-btn');
}
function updateCameraRemovalInput() {
    disarmCameraRemoval();
    const btn = document.getElementById('delete-cameras-btn');
    if (!btn) return;
    const valid = cameraRemovalCodeValid();
    btn.disabled = !valid;
    btn.textContent = deleteCamerasPending ? 'Deleting...' : 'Confirm';
    btn.classList.remove('confirm');
}
function openDeleteAllCamerasModal() {
    resetCameraRemovalConfirmation();
    const modal = document.getElementById('delete-cameras-modal');
    const input = document.getElementById('delete-cameras-code-input');
    const code = document.getElementById('delete-cameras-code');
    if (!modal || !input || !code || !document.getElementById('delete-cameras-btn')) return;
    if (deleteCamerasPending) { modal.classList.add('active'); modal.style.display = 'block'; return; }
    deleteCamerasCode = Math.floor(1000 + Math.random() * 9000).toString();
    code.textContent = deleteCamerasCode;
    code.classList.remove('confirm-status');
    modal.classList.add('active'); modal.style.display = 'block';
    const version = deleteCamerasVersion;
    setTimeout(() => {
        if (version === deleteCamerasVersion && !deleteCamerasPending && modal.classList.contains('active')) input.focus();
    }, 100);
}
function closeDeleteAllCamerasModal() {
    const modal = document.getElementById('delete-cameras-modal');
    if (modal) { modal.classList.remove('active'); modal.style.display = 'none'; }
    resetCameraRemovalConfirmation();
}
async function removeAllCameras() {
    if (deleteCamerasPending) return;
    if (!cameraRemovalCodeValid()) { updateCameraRemovalInput(); return; }
    const btn = document.getElementById('delete-cameras-btn');
    if (deleteCamerasConfirmCount !== 1 || Date.now() >= deleteCamerasDeadline) {
        disarmCameraRemoval();
        deleteCamerasConfirmCount = 1;
        deleteCamerasDeadline = Date.now() + 3000;
        const version = deleteCamerasVersion;
        btn.disabled = false; btn.textContent = 'Click Again to Confirm'; btn.classList.add('confirm');
        deleteCamerasTimer = setTimeout(() => {
            if (version === deleteCamerasVersion && !deleteCamerasPending) updateCameraRemovalInput();
        }, 3000);
        return;
    }
    deleteCamerasPending = true;
    resetCameraRemovalConfirmation();
    closeDeleteAllCamerasModal();
    try {
        await requestCameraRemoval('/api/cameras/delete-all', {});
    } finally {
        deleteCamerasPending = false;
        resetCameraRemovalConfirmation();
    }
}

// Interpret only the current server schema; never invent missing deletion totals.
function orphanCleanupOutcome(data) {
    const counter = value => Number.isSafeInteger(value) && value >= 0;
    if (!data || Array.isArray(data) || typeof data !== 'object' ||
        typeof data.success !== 'boolean' || !counter(data.count) ||
        !counter(data.failures) || !counter(data.skipped_recovery_dirs) ||
        typeof data.interrupted !== 'boolean' || typeof data.limit_reached !== 'boolean' ||
        !Number.isFinite(data.size_mb) || data.size_mb < 0) {
        throw new Error('Invalid cleanup response');
    }
    const complete = data.success && data.failures === 0 &&
        !data.interrupted && !data.limit_reached;
    const preserved = data.skipped_recovery_dirs > 0;
    const reasons = [];
    if (data.failures) reasons.push(`${data.failures} failure(s)`);
    if (data.interrupted) reasons.push('interrupted');
    if (data.limit_reached) reasons.push('inspection limit reached');
    if (!data.success && reasons.length === 0) reasons.push('server reported an unsuccessful pass');
    let message = `Server reported ${data.count} orphaned file(s) deleted (${data.size_mb.toFixed(2)} MB). `;
    message += `${data.skipped_recovery_dirs} recovery/inspection-sensitive directory(s) preserved.`;
    if (!complete) message += ` Cleanup incomplete: ${reasons.join('; ')}. Remaining files may still exist.`;
    return {
        title: !complete ? 'Cleanup incomplete' :
            (preserved ? 'Cleanup finished with preserved directories' : 'Cleanup pass complete'),
        level: complete && !preserved ? 'success' : 'warning',
        message
    };
}

function renderOrphanCleanupOutcome(outcome) {
    const color = outcome.level === 'success' ? 'var(--accent)' :
        (outcome.level === 'warning' ? 'var(--warn-text)' : 'var(--danger)');
    for (const prefix of ['', 'modal-']) {
        const panel = document.getElementById(prefix + 'cleanup-results');
        const text = document.getElementById(prefix + 'cleanup-results-text');
        if (panel && text) {
            const heading = panel.querySelector('h4');
            if (heading) {
                heading.textContent = outcome.title;
                heading.style.color = color;
            }
            text.textContent = outcome.message;
            panel.style.borderLeftColor = color;
            panel.style.display = 'block';
        }
    }
    if (outcome.level === 'success') showSuccess(outcome.message);
    else if (outcome.level === 'warning') showWarning(outcome.message);
    else showError(outcome.message);
}

// Existing page/modal controls; this UI guard is not server deletion authority.
function orphanCleanupButtons() {
    return Array.from(document.querySelectorAll('button[onclick="cleanupOrphanedRecordings()"]'));
}
function resetOrphanCleanupConfirmation() {
    orphanedCleanupVersion++;
    if (orphanedCleanupTimer !== null) clearTimeout(orphanedCleanupTimer);
    orphanedCleanupTimer = null;
    const buttons = new Set(orphanCleanupButtons());
    if (orphanedCleanupButton) buttons.add(orphanedCleanupButton);
    for (const button of buttons) {
        button.textContent = orphanedCleanupPending ? 'Cleaning up...' : 'Cleanup Orphaned Recordings';
        button.disabled = orphanedCleanupPending;
        button.classList.remove('confirm');
    }
    orphanedCleanupConfirmed = false;
    orphanedCleanupButton = null;
    orphanedCleanupDeadline = 0;
}
async function cleanupOrphanedRecordings(trigger = globalThis.event) {
    if (orphanedCleanupPending) { resetOrphanCleanupConfirmation(); return; }
    const target = trigger?.currentTarget || trigger?.target || trigger;
    const btn = target?.closest?.('button') || target;
    if (!btn || !orphanCleanupButtons().includes(btn) || !btn.isConnected ||
        btn.disabled || btn.getClientRects().length === 0) {
        resetOrphanCleanupConfirmation();
        return;
    }
    if (!orphanedCleanupConfirmed || orphanedCleanupButton !== btn || Date.now() >= orphanedCleanupDeadline) {
        resetOrphanCleanupConfirmation();
        orphanedCleanupConfirmed = true;
        orphanedCleanupButton = btn;
        orphanedCleanupDeadline = Date.now() + 3000;
        const version = orphanedCleanupVersion;
        btn.textContent = 'Click Again to Confirm';
        btn.classList.add('confirm');
        orphanedCleanupTimer = setTimeout(() => {
            if (version === orphanedCleanupVersion && !orphanedCleanupPending) resetOrphanCleanupConfirmation();
        }, 3000);
        return;
    }
    orphanedCleanupPending = true;
    resetOrphanCleanupConfirmation();
    for (const prefix of ['', 'modal-']) {
        const panel = document.getElementById(prefix + 'cleanup-results');
        if (panel) panel.style.display = 'none';
    }
    let responseStatus = null;
    try {
        const request = fetch('/api/recordings/cleanup-orphaned', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' }
        });
        if (typeof watchOperations === 'function') watchOperations();
        const response = await request;
        responseStatus = response.status;
        if (!response.ok) throw new Error('Cleanup HTTP response was unsuccessful');
        renderOrphanCleanupOutcome(orphanCleanupOutcome(await response.json()));
    } catch (error) {
        console.error('Unable to verify orphan cleanup result:', error);
        const status = Number.isInteger(responseStatus) ? ` (HTTP ${responseStatus})` : '';
        renderOrphanCleanupOutcome({
            title: 'Cleanup outcome not verified',
            level: 'error',
            message: `Cleanup outcome could not be verified${status}. Files may have been removed; no deletion totals are confirmed. Review server state before another attempt. No automatic retry was made.`
        });
    } finally {
        orphanedCleanupPending = false;
        resetOrphanCleanupConfirmation();
    }
}
document.addEventListener('click', e => {
    if (orphanedCleanupConfirmed && !orphanedCleanupButton?.contains(e.target)) resetOrphanCleanupConfirmation();
}, true);
document.addEventListener('keydown', e => {
    if (e.key === 'Escape' && orphanedCleanupConfirmed) resetOrphanCleanupConfirmation();
}, true);
document.addEventListener('visibilitychange', () => {
    if (document.hidden && orphanedCleanupConfirmed) resetOrphanCleanupConfirmation();
});

// Drag a camera by its handle to change the order. The list is redrawn often, so the page listens, not the rows.
let draggedCamera = null;
function cameraDropTarget(e) {
    const row = draggedCamera && e.target.closest?.('.camera-box');
    return row && row !== draggedCamera && row.parentNode === draggedCamera.parentNode ? row : null;
}
function clearCameraDropMark() {
    document.querySelectorAll('.camera-box.drag-over').forEach(row => row.classList.remove('drag-over'));
}
document.addEventListener('dragstart', e => {
    draggedCamera = e.target.closest?.('.drag-handle') ? e.target.closest('.camera-box') : null;
    if (!draggedCamera) return;
    draggedCamera.classList.add('dragging');
    e.dataTransfer.effectAllowed = 'move';
    e.dataTransfer.setData('text/plain', draggedCamera.dataset.cameraId); // Firefox starts no drag without data
});
document.addEventListener('dragover', e => {
    if (!draggedCamera) return;
    clearCameraDropMark();
    const row = cameraDropTarget(e);
    if (!row) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'move';
    row.classList.add('drag-over');
});
document.addEventListener('drop', e => {
    const row = cameraDropTarget(e);
    if (!row) return;
    e.preventDefault();
    const down = draggedCamera.compareDocumentPosition(row) & Node.DOCUMENT_POSITION_FOLLOWING;
    row.parentNode.insertBefore(draggedCamera, down ? row.nextSibling : row);
    saveNewOrder();
});
document.addEventListener('dragend', () => {
    draggedCamera?.classList.remove('dragging');
    draggedCamera = null;
    clearCameraDropMark();
});

function saveNewOrder() {
    const container = document.getElementById('modal-camera-list') || document.getElementById('camera-list');
    if (!container) return;

    const cameraBoxes = container.querySelectorAll('.camera-box');
    const order = Array.from(cameraBoxes).map(box => box.dataset.cameraId);

    fetch('/api/cameras/reorder', {
        method: 'POST',
        headers: {
            'Content-Type': 'application/json',
        },
        body: JSON.stringify({ order: order })
    })
    .then(response => {
        if (!response.ok) throw new Error('Failed to save order');
        return fetch('/api/cameras');
    })
    .then(response => response.text())
    .then(html => {
        setCameraLists(html);
        if (typeof loadTimelineCameras === 'function') {
            loadTimelineCameras();
        }
    })
    .catch(error => {
        console.error('Error saving camera order:', error);
        showError('Failed to save camera order. Please try again.');
    });
}
