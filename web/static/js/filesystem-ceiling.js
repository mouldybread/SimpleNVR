// Filesystem usage ceiling row for the Cameras dialog (issue #14, CP3).
// Adds its field to the Storage part of the Cameras dialog.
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
        text.textContent = 'Now ' + used;
        if (syncInput) input.value = String(data.max_filesystem_used_percent);
    }

    function showUnavailable() {
        const text = document.getElementById('filesystem-usage-text');
        if (text) text.textContent = 'Disk usage could not be loaded.';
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

    function buildField() {
        const input = uiInput('number', { min: String(MIN_PERCENT), max: String(MAX_PERCENT), step: '1', value: '80' });
        const field = uiField('filesystem-ceiling-input', 'Delete the oldest recordings when the disk is fuller than', input, {
            unit: '%',
            hint: 'This covers the whole disk that holds the recordings, including files that are not from SimpleNVR.'
        });
        field.id = SECTION_ID;
        const usage = uiNode('span', 'Checking disk usage...', 'field-note');
        usage.id = 'filesystem-usage-text';
        input.parentNode.appendChild(uiButton('filesystem-ceiling-button', 'Set', 'btn', saveCeiling));
        input.parentNode.appendChild(usage);
        return field;
    }

    function ensureSection() {
        if (document.getElementById(SECTION_ID)) return true;
        const storage = document.getElementById('camera-storage');
        if (!storage) return false;
        storage.appendChild(buildField());
        return true;
    }

    window.openCameraSettings = function () {
        const result = baseOpen.apply(this, arguments);
        if (ensureSection()) refresh(true);
        return result;
    };
})();
