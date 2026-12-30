// The recording mode menu of a camera, and changing several cameras at once: the checkboxes in the Cameras dialog and the
// bar above the table.
const RECORDING_MODES = [
    ['continuous', 'Continuous', 'Starts recording now and keeps going, in 10-minute files.'],
    ['event_based', 'Event Based', 'Records when an event arrives, including the 30 seconds before it.'],
    ['no_recording', 'No Recording', 'Stops recording. Live view only.']
];
const selectedCameraSet = new Set();

function dialogCameraRows() {
    return [...document.querySelectorAll('#modal-camera-list .camera-box')];
}
// In the order they are shown.
function selectedCameraIds() {
    return dialogCameraRows().map(row => row.dataset.cameraId).filter(id => selectedCameraSet.has(id));
}
function clearCameraSelection() {
    selectedCameraSet.clear();
    showCameraSelection();
}

// The bar is not part of the list, so a redraw of the list does not disturb it.
function cameraBulkMarkup() {
    return `<div id="camera-bulk" class="camera-bulk" hidden>
                            <label><input type="checkbox" id="bulk-all"><span id="bulk-count">Select all</span></label>
                            <div id="bulk-actions" class="bulk-actions" hidden>
                                <details class="menu mode-menu"><summary class="btn-mode"><span>Recording mode</span>${iconSvgMarkup('chevron-down', 'icon-sm')}</summary><div class="menu-panel"></div></details>
                                <button type="button" class="btn" onclick="startRecording(...selectedCameraIds())">Start Recording</button>
                                <button type="button" class="btn" onclick="stopRecording(...selectedCameraIds())">Stop Recording</button>
                                <div class="camera-retention"><label for="bulk-retention">Keep for</label><input type="number" id="bulk-retention" min="0" max="365"><span>days</span>${hintMarkup('Older recordings of the selected cameras are deleted. 0 = no age limit.', 'Keep recordings of the selected cameras')}<button type="button" class="btn-update" onclick="updateSelectedRetention()">Save</button></div>
                            </div>
                        </div>`;
}

// Puts the selection back after a redraw and updates the bar. Cameras that are gone are forgotten.
function showCameraSelection() {
    const bar = document.getElementById('camera-bulk');
    if (!bar) return;
    const rows = dialogCameraRows(), ids = rows.map(row => row.dataset.cameraId);
    for (const id of [...selectedCameraSet]) if (!ids.includes(id)) selectedCameraSet.delete(id);
    for (const row of rows) row.querySelector('.camera-select').checked = selectedCameraSet.has(row.dataset.cameraId);
    const all = document.getElementById('bulk-all'), count = selectedCameraSet.size;
    bar.hidden = !rows.length;
    all.checked = count > 0 && count === rows.length;
    all.indeterminate = count > 0 && count < rows.length;
    document.getElementById('bulk-count').textContent = count ? `${count} selected` : 'Select all';
    document.getElementById('bulk-actions').hidden = !count;
}

document.addEventListener('change', event => {
    if (event.target.id === 'bulk-all') {
        for (const row of dialogCameraRows()) event.target.checked ? selectedCameraSet.add(row.dataset.cameraId) : selectedCameraSet.delete(row.dataset.cameraId);
    } else if (event.target.matches?.('#modal-camera-list .camera-select')) {
        const id = event.target.closest('.camera-box').dataset.cameraId;
        event.target.checked ? selectedCameraSet.add(id) : selectedCameraSet.delete(id);
    } else return;
    showCameraSelection();
});

// The menu is filled when it opens. `toggle` does not bubble, so it is caught on the way down.
document.addEventListener('toggle', event => {
    const menu = event.target;
    if (!menu.open || !menu.matches?.('.mode-menu')) return;
    const row = menu.closest('.camera-box');
    if (row && recordingControlPending.has(row.dataset.cameraId)) { menu.open = false; return; }
    menu.querySelector('.menu-panel').replaceChildren(...RECORDING_MODES.map(([mode, title, text]) => {
        const button = uiNode('button', '', 'mode-choice');
        button.type = 'button';
        button.append(uiNode('strong', title), uiNode('span', text));
        if (row?.dataset.mode === mode) button.setAttribute('aria-current', 'true');
        button.addEventListener('click', () => {
            menu.open = false;
            if (row?.dataset.mode === mode) return;
            const ids = row ? [row.dataset.cameraId] : selectedCameraIds();
            changeRecordingMode(mode, ...ids);
        });
        return button;
    }));
}, true);
