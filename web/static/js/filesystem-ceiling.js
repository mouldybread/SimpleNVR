// Filesystem usage ceiling row for the Cameras dialog (issue #14, CP3).
// Adds a section to the camera settings modal without changing modals.js.
(function () {
    'use strict';

    const ENDPOINT = '/api/storage/ceiling';
    const SECTION_ID = 'filesystem-ceiling-section';
    const MIN_PERCENT = 10;
    const MAX_PERCENT = 95;
    const baseOpen = window.openCameraSettings;
    if (typeof baseOpen !== 'function') return;

    let saving = false;

    function notify(kind, message) {
        const fn = kind === 'error' ? window.showError : window.showSuccess;
        if (typeof fn === 'function') fn(message);
    }

    function isPercent(value) {
        return typeof value === 'number' && Number.isFinite(value);
    }

    function validResponse(data) {
        return data !== null && typeof data === 'object' &&
            Number.isInteger(data.max_filesystem_used_percent) &&
            Number.isInteger(data.filesystem_prune_trigger_percent) &&
            (data.filesystem_used_percent === null || isPercent(data.filesystem_used_percent));
    }

    // The ceiling is shown in the input; the trigger level is not shown at all.
    function render(data, syncInput) {
        const text = document.getElementById('filesystem-usage-text');
        const input = document.getElementById('filesystem-ceiling-input');
        if (!text || !input) return;
        const used = data.filesystem_used_percent === null
            ? 'unknown'
            : data.filesystem_used_percent.toFixed(1) + '%';
        text.textContent = 'Filesystem used: ' + used + '.';
        if (syncInput) input.value = String(data.max_filesystem_used_percent);
    }

    function showUnavailable() {
        const text = document.getElementById('filesystem-usage-text');
        if (text) text.textContent = 'Filesystem usage could not be loaded.';
    }

    function readJson(response) {
        const type = (response.headers.get('Content-Type') || '').split(';')[0].trim().toLowerCase();
        if (!response.ok || type !== 'application/json') throw new Error('Unexpected response (HTTP ' + response.status + ')');
        return response.json().then(function (data) {
            if (!validResponse(data)) throw new Error('Unexpected response body');
            return data;
        });
    }

    function refresh(syncInput) {
        return fetch(ENDPOINT, { cache: 'no-store' })
            .then(readJson)
            .then(function (data) { render(data, syncInput); })
            .catch(function (error) {
                console.error('Failed to load filesystem usage:', error);
                showUnavailable();
            });
    }

    function saveCeiling() {
        if (saving) return;
        const input = document.getElementById('filesystem-ceiling-input');
        const button = document.getElementById('filesystem-ceiling-button');
        if (!input || !button) return;
        const raw = input.value.trim();
        const percent = /^[0-9]{1,3}$/.test(raw) ? parseInt(raw, 10) : NaN;
        if (!(percent >= MIN_PERCENT && percent <= MAX_PERCENT)) {
            notify('error', 'Enter a whole number from ' + MIN_PERCENT + ' to ' + MAX_PERCENT);
            return;
        }
        saving = true;
        button.disabled = true;
        fetch(ENDPOINT, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ max_filesystem_used_percent: percent })
        })
            .then(readJson)
            .then(function (data) {
                render(data, true);
                notify('success', 'Filesystem usage ceiling updated');
            })
            .catch(function (error) {
                console.error('Failed to update filesystem ceiling:', error);
                notify('error', 'Failed to update filesystem usage ceiling');
            })
            .then(function () {
                saving = false;
                button.disabled = false;
            });
    }

    // Order: heading, then one line (ceiling input, Set Ceiling button, the used percentage), then the note.
    function buildSection() {
        const section = document.createElement('div');
        section.className = 'config-subsection';
        section.id = SECTION_ID;

        const heading = document.createElement('h3');
        heading.textContent = 'Filesystem Usage';

        const row = document.createElement('div');
        row.style.cssText = 'display: flex; align-items: center; gap: 10px; flex-wrap: wrap;';

        const label = document.createElement('label');
        label.htmlFor = 'filesystem-ceiling-input';
        label.style.cssText = 'margin: 0; white-space: nowrap;';
        label.textContent = 'Maximum filesystem used (%):';

        const input = document.createElement('input');
        input.type = 'number';
        input.id = 'filesystem-ceiling-input';
        input.min = String(MIN_PERCENT);
        input.max = String(MAX_PERCENT);
        input.step = '1';
        input.value = '80';
        input.style.width = '80px';

        const button = document.createElement('button');
        button.type = 'button';
        button.id = 'filesystem-ceiling-button';
        button.className = 'btn';
        button.textContent = 'Set Ceiling';
        button.addEventListener('click', saveCeiling);

        const usage = document.createElement('span');
        usage.id = 'filesystem-usage-text';
        usage.style.cssText = 'margin-left: 8px; white-space: nowrap;';
        usage.textContent = 'Checking filesystem usage...';

        const note = document.createElement('p');
        note.style.cssText = 'margin: 8px 0 0 0; color: var(--text-2);';
        note.textContent = 'This percentage covers the whole recordings filesystem, including data that is not SimpleNVR media.';

        row.append(label, input, button, usage);
        section.append(heading, row, note);
        return section;
    }

    function ensureSection() {
        if (document.getElementById(SECTION_ID)) return true;
        const list = document.getElementById('modal-camera-list');
        const anchor = list && list.closest('.config-subsection');
        if (!anchor || !anchor.parentNode) return false;
        anchor.parentNode.insertBefore(buildSection(), anchor);
        return true;
    }

    window.openCameraSettings = function () {
        const result = baseOpen.apply(this, arguments);
        if (ensureSection()) refresh(true);
        return result;
    };
})();
