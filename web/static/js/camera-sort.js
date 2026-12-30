// Draws the camera list and sorts the table in the Cameras dialog by the column that was clicked.
// Sorting changes only what this page shows. The saved order, which playback uses as well, changes
// only when a camera is dragged, so the drag handles are hidden while the table is sorted.
const CAMERA_STATUS_RANK = { 'status-failed': 0, 'status-recording': 1, 'status-idle': 2 };
const CAMERA_SORT_VALUES = {
    name: row => row.querySelector('.camera-title').textContent.trim(),
    status: row => CAMERA_STATUS_RANK[row.querySelector('.status-failed, .status-recording, .status-idle').classList[0]],
    mode: row => row.querySelector('.btn-mode').textContent.trim(),
    // The saved number, not one that is being typed. 0 means no age limit, which is the longest.
    keep: row => Number(row.querySelector('.camera-retention input').defaultValue) || Infinity,
    disk: row => cameraDiskBytes(row.querySelector('.number').textContent)
};
let cameraSort = null; // {key, down}, or null for the saved order

// "125.5 MB" as a number; null when the size is not known.
function cameraDiskBytes(text) {
    const match = /^([\d.]+) ([KMGTPE]?)B$/.exec(text.trim());
    return match ? Number(match[1]) * 1024 ** ' KMGTPE'.indexOf(match[2] || ' ') : null;
}

function compareCameras(a, b, down) {
    if (a === b) return 0;
    if (a === null || b === null) return a === null ? 1 : -1; // unknown sizes stay at the end
    const order = typeof a === 'string' ? a.localeCompare(b, undefined, { numeric: true, sensitivity: 'base' }) : a < b ? -1 : 1;
    return down ? -order : order;
}

function sortCameraList(list) {
    const table = list.querySelector('.camera-table');
    if (!table) return;
    const body = table.querySelector('tbody'), rows = [...body.querySelectorAll('.camera-box')];
    // Rows just drawn are in the saved order. Remember it, to return to it and to order equal rows.
    if (rows.some(row => row.dataset.order === undefined)) rows.forEach((row, index) => { row.dataset.order = index; });
    const items = rows.map(row => ({ row, order: Number(row.dataset.order), value: cameraSort && CAMERA_SORT_VALUES[cameraSort.key](row) }));
    items.sort((a, b) => (cameraSort && compareCameras(a.value, b.value, cameraSort.down)) || a.order - b.order);
    if (items.some((item, index) => item.row !== rows[index])) body.append(...items.map(item => item.row));
    table.classList.toggle('sorted', !!cameraSort);
    for (const button of table.querySelectorAll('button[data-sort]')) {
        const active = cameraSort?.key === button.dataset.sort, heading = button.closest('th');
        if (active) heading.setAttribute('aria-sort', cameraSort.down ? 'descending' : 'ascending');
        else heading.removeAttribute('aria-sort');
    }
}

// Every redraw of a camera list goes through here. Only the dialog's list can be sorted.
function drawCameraList(list, html) {
    if (!list) return;
    if (list.id !== 'modal-camera-list') { list.innerHTML = html; return; }
    const focused = document.activeElement?.dataset?.sort; // a column heading keeps the keyboard focus
    list.innerHTML = html;
    sortCameraList(list);
    if (focused !== undefined) list.querySelector(`button[data-sort="${focused}"]`)?.focus();
}

// Write a camera-list fragment to the page's list and to the Cameras dialog's list, whichever exist.
function setCameraLists(html) {
    for (const id of ['camera-list', 'modal-camera-list']) drawCameraList(document.getElementById(id), html);
    if (typeof updateSectionHeight === 'function') updateSectionHeight('cameras-content');
}

// One click sorts, the next turns it around, the third goes back to the saved order. Disk use starts with the largest.
function nextCameraSort(current, key) {
    const first = key === 'disk';
    if (!key) return null;
    if (current?.key !== key) return { key, down: first };
    return current.down === first ? { key, down: !first } : null;
}

document.addEventListener('click', e => {
    const button = e.target.closest?.('#modal-camera-list button[data-sort]');
    if (!button) return;
    cameraSort = nextCameraSort(cameraSort, button.dataset.sort);
    sortCameraList(document.getElementById('modal-camera-list'));
    // The button for the saved order is gone now; keep the keyboard in the table.
    if (!button.dataset.sort) document.querySelector('#modal-camera-list button[data-sort="name"]').focus();
});
