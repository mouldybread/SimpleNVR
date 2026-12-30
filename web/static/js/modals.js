// Modal management

// Live Stream Modal
let currentVideo = null;

function viewLiveStream(cameraName) {
    let streamPath;
    try {
        if (typeof cameraName !== 'string' || cameraName.length === 0 || cameraName === '.' || cameraName === '..') throw new Error('Unsupported camera name');
        streamPath = '/api/stream/' + encodeURIComponent(cameraName);
    } catch (_) {
        showError('Camera name cannot be used for live playback; review the camera configuration.');
        return;
    }
    let modal = document.getElementById('liveModal');
    
    // Create modal if it doesn't exist
    if (!modal) {
        createLiveModal();
        modal = document.getElementById('liveModal');
    }
    
    const title = document.getElementById('modalTitle');
    const container = document.getElementById('streamContainer');
    
    if (title) {
        title.textContent = 'Live Feed: ' + cameraName;
    }
    
    modal.classList.add('active');
    modal.style.display = 'block';
    
    container.innerHTML = '<video id="liveVideo" controls autoplay muted></video>';
    
    currentVideo = document.getElementById('liveVideo');
    currentVideo.src = streamPath;
}

function createLiveModal() {
    document.body.insertAdjacentHTML('beforeend', `
        <div id="liveModal" class="modal">
            <div class="modal-content dialog-wide" role="dialog" aria-modal="true" aria-labelledby="modalTitle">
                <button type="button" class="close" aria-label="Close" onclick="closeLiveModal()">&times;</button>
                <h2 id="modalTitle">Live Feed</h2>
                <div id="streamContainer" class="dialog-body flush"></div>
            </div>
        </div>
    `);
    const modal = document.getElementById('liveModal');
    modal.onclick = (e) => { if (e.target === modal) closeLiveModal(); };
}

function closeLiveModal() {
    const modal = document.getElementById('liveModal');
    if (!modal) return;
    
    modal.classList.remove('active');
    modal.style.display = 'none';
    
    if (currentVideo) {
        currentVideo.pause();
        currentVideo.src = '';
        currentVideo = null;
    }
}

// Recording Mode Modal
function showModeModal(cameraId, currentMode) {
    const modal = document.getElementById('mode-modal');
    if (!modal) {
        createModeModal();
        setTimeout(() => showModeModal(cameraId, currentMode), 100);
        return;
    }

    document.getElementById('mode-camera-id').value = cameraId;
    const row = [...document.querySelectorAll('#modal-camera-list .camera-box')].find(item => item.dataset.cameraId === cameraId);
    const name = row && row.querySelector('.camera-title');
    document.getElementById('mode-title').textContent = name ? 'Recording Mode: ' + name.textContent : 'Recording Mode';
    
    // Set radio button selection
    const radios = document.getElementsByName('recording-mode');
    for (let radio of radios) {
        radio.checked = (radio.value === currentMode);
    }

    modal.classList.add('active');
    modal.style.display = 'block';
}

function closeModeModal() {
    const modal = document.getElementById('mode-modal');
    if (!modal) return;
    
    modal.classList.remove('active');
    modal.style.display = 'none';
}

function updateRecordingMode() {
    const cameraId = document.getElementById('mode-camera-id').value;
    const radios = document.getElementsByName('recording-mode');
    let selectedMode = '';
    
    for (let radio of radios) {
        if (radio.checked) {
            selectedMode = radio.value;
            break;
        }
    }

    if (!selectedMode) {
        showError('Please select a recording mode');
        return;
    }

    fetch('/api/cameras/update-mode', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
            id: cameraId,
            mode: selectedMode
        })
    })
    .then(response => {
        if (!response.ok) throw new Error('Failed to update recording mode');
        return response.text();
    })
    .then(html => {
        document.getElementById('camera-list').innerHTML = html;
        // Also update modal camera list if modal is open
        const modalList = document.getElementById('modal-camera-list');
        if (modalList) {
            modalList.innerHTML = html;
        }
        if (typeof updateSectionHeight === 'function') {
            updateSectionHeight('cameras-content');
        }
        closeModeModal();
        showSuccess('Recording mode updated');
    })
    .catch(error => {
        console.error('Error updating recording mode:', error);
        showError('Failed to update recording mode: ' + error.message);
    });
}

function createModeModal() {
    const choice = (value, title, text) => `
                    <label class="choice"><input type="radio" name="recording-mode" value="${value}"><strong>${title}</strong><span>${text}</span></label>`;
    document.body.insertAdjacentHTML('beforeend', `
        <div id="mode-modal" class="modal">
            <div class="modal-content" role="dialog" aria-modal="true" aria-labelledby="mode-title">
                <button type="button" class="close" aria-label="Close" onclick="closeModeModal()">&times;</button>
                <h2 id="mode-title">Recording Mode</h2>
                <div class="dialog-body">
                    <input type="hidden" id="mode-camera-id">${choice('continuous', 'Continuous', 'Always recording, in 10-minute files.')}${choice('event_based', 'Event Based', 'Records when an event arrives, including the 30 seconds before it.')}${choice('no_recording', 'No Recording', 'Live view only.')}
                </div>
                <div class="dialog-footer">
                    <button type="button" onclick="closeModeModal()" class="btn">Cancel</button>
                    <button type="button" onclick="updateRecordingMode()" class="btn btn-primary">Save</button>
                </div>
            </div>
        </div>
    `);
    const modal = document.getElementById('mode-modal');
    modal.onclick = (e) => { if (e.target === modal) closeModeModal(); };
}

// Camera Settings Modal
function openCameraSettings() {
    let modal = document.getElementById('camera-settings-modal');
    if (!modal) {
        createCameraSettingsModal();
        modal = document.getElementById('camera-settings-modal');
    }
    
    // Load camera list into modal
    fetch('/api/cameras')
        .then(response => response.text())
        .then(html => {
            document.getElementById('modal-camera-list').innerHTML = html;
        })
        .catch(error => {
            console.error('Failed to load cameras:', error);
            showError('Failed to load cameras');
        });
    
    modal.classList.add('active');
    modal.style.display = 'block';
}

function closeCameraSettings() {
    const modal = document.getElementById('camera-settings-modal');
    if (!modal) return;
    
    modal.classList.remove('active');
    modal.style.display = 'none';
}

function createCameraSettingsModal() {
    document.body.insertAdjacentHTML('beforeend', `
        <div id="camera-settings-modal" class="modal">
            <div class="modal-content dialog-wide" role="dialog" aria-modal="true" aria-label="Cameras">
                <button type="button" class="close" aria-label="Close" onclick="closeCameraSettings()">&times;</button>
                <h2>Cameras</h2>
                <div class="dialog-body">
                    <div class="dialog-section"><div id="modal-camera-list"></div></div>

                    <div class="dialog-section dialog-columns">
                        <div>
                            <h3>Add cameras</h3>
                            <form id="modal-add-camera-form">
                                <div class="field-row">
                                    <div class="field"><div class="field-head"><label for="modal-camera-name">Name</label></div><input type="text" id="modal-camera-name" name="camera-name" required></div>
                                    <div class="field"><div class="field-head"><label for="modal-rtsp-url">RTSP address</label></div>
                                        <div class="field-control"><input type="text" id="modal-rtsp-url" name="rtsp-url" placeholder="rtsp://..." required><button type="submit" class="btn btn-primary">Add</button></div></div>
                                </div>
                            </form>
                            <form id="modal-go2rtc-form" class="field">
                                <div class="field-head"><label for="modal-go2rtc-url">Import from go2rtc</label>${hintMarkup('Adds a camera for every stream that go2rtc offers at this address.', 'Import from go2rtc')}</div>
                                <div class="field-control"><input type="text" id="modal-go2rtc-url" name="go2rtc-url" value="http://go2rtc:1984"><button type="submit" class="btn">Import</button></div>
                            </form>
                        </div>
                        <div id="camera-storage">
                            <h3>Storage</h3>
                            <div class="field">
                                <div class="field-head"><label for="modal-retention-all">Keep recordings of all cameras for</label>${hintMarkup('Older recordings are deleted. 0 = no age limit. This replaces the number of every camera in the list.', 'Keep recordings of all cameras')}</div>
                                <div class="field-control"><input type="number" id="modal-retention-all" min="0" max="365" value="7"><span class="field-note">days</span><button type="button" onclick="setAllRetentionFromModal()" class="btn">Set for All</button></div>
                            </div>
                        </div>
                    </div>

                    <div class="dialog-section">
                        <h3>Delete data</h3>
                        <div class="dialog-actions">
                            <button type="button" onclick="cleanupOrphanedRecordings()" class="btn btn-danger">Cleanup Orphaned Recordings</button>
                            <button type="button" onclick="openClearEventsModal()" class="btn btn-danger">Clear All Events</button>
                            <button type="button" onclick="openDeleteAllRecordingsModal()" class="btn btn-danger">Delete All Recordings</button>
                            <button type="button" onclick="openDeleteAllCamerasModal()" class="btn btn-danger">Remove All Cameras</button>
                        </div>
                        <div id="modal-cleanup-results" style="display: none;"><h4>Cleanup Complete</h4><p id="modal-cleanup-results-text"></p></div>
                    </div>
                </div>
            </div>
        </div>
    `);
    setupModalCameraForms();
    const modal = document.getElementById('camera-settings-modal');
    modal.onclick = (e) => { if (e.target === modal) closeCameraSettings(); };
}

function setupModalCameraForms() {
    const addForm = document.getElementById('modal-add-camera-form');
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
                addForm.reset();
                showSuccess('Camera added successfully');
            })
            .catch(error => {
                console.error('Error adding camera:', error);
                showError('Failed to add camera');
            });
        };
    }
    
    const scanForm = document.getElementById('modal-go2rtc-form');
    if (scanForm) {
        scanForm.onsubmit = (e) => {
            e.preventDefault();
            const formData = new FormData(scanForm);
            
            fetch('/api/go2rtc/scan', {
                method: 'POST',
                body: formData
            })
            .then(async response => {
                if (!response.ok) {
                    const errorMsg = await response.text();
                    throw new Error(errorMsg || 'Failed to scan go2rtc');
                }
                return response.text();
            })
            .then(html => {
                setCameraLists(html);
                showSuccess('Go2RTC streams imported successfully');
            })
            .catch(error => {
                console.error('Error scanning go2rtc:', error);
                showError(error.message);
            });
        };
    }
}

// Clear All Events: per-attempt UI confirmation, not server authorization.
let clearEventsCode = '';
let clearEventsConfirmCount = 0;
let clearEventsPending = false;
let clearEventsVersion = 0;
let clearEventsTimer = null;
let clearEventsDeadline = 0;

function disarmEventClear() {
    clearEventsVersion++;
    if (clearEventsTimer !== null) clearTimeout(clearEventsTimer);
    clearEventsTimer = null;
    clearEventsDeadline = 0;
    clearEventsConfirmCount = 0;
}
function resetEventClearConfirmation() {
    disarmEventClear();
    clearEventsCode = '';
    const input = document.getElementById('clear-events-code-input');
    if (input) { input.value = ''; input.disabled = clearEventsPending; }
    const code = document.getElementById('clear-events-code');
    if (code) {
        code.textContent = clearEventsPending
            ? 'Clearing. This can take a few minutes. You can close this dialog.'
            : 'Reopen this dialog to confirm another attempt';
        code.classList.add('confirm-status');
    }
    const btn = document.getElementById('clear-events-btn');
    if (btn) { btn.disabled = true; btn.textContent = 'Confirm'; btn.classList.remove('confirm'); if (clearEventsPending) btn.textContent = 'Clearing...'; }
}
function eventClearCodeValid() {
    const modal = document.getElementById('clear-events-modal');
    const input = document.getElementById('clear-events-code-input');
    const code = document.getElementById('clear-events-code');
    return !clearEventsPending && /^[0-9]{4}$/.test(clearEventsCode) &&
        modal?.classList.contains('active') && input?.value === clearEventsCode &&
        code?.textContent === clearEventsCode && !!document.getElementById('clear-events-btn');
}
function updateEventClearInput() {
    disarmEventClear();
    const btn = document.getElementById('clear-events-btn');
    if (!btn) return;
    const valid = eventClearCodeValid();
    btn.disabled = !valid;
    btn.textContent = clearEventsPending ? 'Clearing...' : 'Confirm';
    btn.classList.remove('confirm');
}
function openClearEventsModal() {
    resetEventClearConfirmation();
    const modal = document.getElementById('clear-events-modal');
    const input = document.getElementById('clear-events-code-input');
    const code = document.getElementById('clear-events-code');
    if (!modal || !input || !code || !document.getElementById('clear-events-btn')) return;
    if (clearEventsPending) { modal.classList.add('active'); modal.style.display = 'block'; return; }
    clearEventsCode = Math.floor(1000 + Math.random() * 9000).toString();
    code.textContent = clearEventsCode;
    code.classList.remove('confirm-status');
    modal.classList.add('active'); modal.style.display = 'block';
    const version = clearEventsVersion;
    setTimeout(() => {
        if (version === clearEventsVersion && !clearEventsPending && modal.classList.contains('active')) input.focus();
    }, 100);
}
function closeClearEventsModal() {
    const modal = document.getElementById('clear-events-modal');
    if (modal) { modal.classList.remove('active'); modal.style.display = 'none'; }
    resetEventClearConfirmation();
}
function eventClearOutcome(data) {
    if (!data || Array.isArray(data) || typeof data !== 'object' || typeof data.success !== 'boolean') throw new Error('Invalid event-clear response');
    if (!data.success) return {
        confirmed:false,
        message:'Server did not confirm a successful event-metadata clear. Metadata may already have changed; no cleared count is confirmed. Review state before reopening this dialog for fresh confirmation.'
    };
    if (!Number.isSafeInteger(data.count) || data.count < 0) throw new Error('Invalid event-clear count');
    return {confirmed:true,message:`Server reported ${data.count} event record(s) cleared. This clears event metadata, not recording files.`};
}
function eventClearRefreshWarning(error) {
    console.error('Event-clear response received, but display refresh failed:', error);
    showWarning('Event-clear response received, but the event display could not refresh. Reload to review current metadata.');
}
async function clearAllEvents() {
    if (clearEventsPending) return;
    if (!eventClearCodeValid()) { updateEventClearInput(); return; }
    const btn = document.getElementById('clear-events-btn');
    if (clearEventsConfirmCount !== 1 || Date.now() >= clearEventsDeadline) {
        disarmEventClear();
        clearEventsConfirmCount = 1;
        clearEventsDeadline = Date.now() + 3000;
        const version = clearEventsVersion;
        btn.disabled = false; btn.textContent = 'Click Again to Confirm'; btn.classList.add('confirm');
        clearEventsTimer = setTimeout(() => {
            if (version === clearEventsVersion && !clearEventsPending) updateEventClearInput();
        }, 3000);
        return;
    }
    clearEventsPending = true;
    resetEventClearConfirmation();
    let responseStatus = null, responseReceived = false;
    try {
        const response = await fetch('/api/events/clear-all', {method:'POST',redirect:'error'});
        responseStatus = response.status;
        if (!response.ok || response.status !== 200 || response.redirected) throw new Error('Unexpected event-clear response');
        const contentType = (response.headers.get('Content-Type') || '').split(';')[0].trim().toLowerCase();
        if (contentType !== 'application/json') throw new Error('Expected event-clear JSON');
        const outcome = eventClearOutcome(await response.json());
        responseReceived = true;
        if (!outcome.confirmed) { showWarning(outcome.message); return; }
        showSuccess(outcome.message);
        closeClearEventsModal();
        if (typeof refreshEventsList === 'function') Promise.resolve(refreshEventsList()).catch(eventClearRefreshWarning);
    } catch (error) {
        if (responseReceived) eventClearRefreshWarning(error);
        else {
            console.error('Unable to verify event-clear outcome:', error);
            const status = Number.isInteger(responseStatus) ? ` (HTTP ${responseStatus})` : '';
            showError(`Event-clear outcome could not be verified${status}. Event metadata may already have changed; completion and persistence are not verified and no cleared count is confirmed. Review server state before reopening this dialog for fresh confirmation. No automatic retry was made.`);
        }
    } finally {
        clearEventsPending = false;
        resetEventClearConfirmation();
    }
}

document.addEventListener('DOMContentLoaded', () => {
    const input = document.getElementById('clear-events-code-input');
    if (input) input.oninput = updateEventClearInput;
    const modal = document.getElementById('clear-events-modal');
    if (modal) modal.onclick = e => { if (e.target === modal) closeClearEventsModal(); };
});

// Close modals when clicking outside
window.onclick = function(event) {
    const liveModal = document.getElementById('liveModal');
    if (event.target === liveModal) {
        closeLiveModal();
    }
};
