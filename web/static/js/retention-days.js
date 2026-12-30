// Retention days as an optional maximum age (issue #14, CP5): 0 means no age limit.
(function () {
    'use strict';

    const MAX_DAYS = 365;
    const INVALID = 'Please enter a whole number of days from 0 to 365 (0 = no age limit)';

    function notify(kind, message) {
        const fn = kind === 'error' ? window.showError : window.showSuccess;
        if (typeof fn === 'function') fn(message);
    }

    function parseDays(raw) {
        const text = String(raw === undefined || raw === null ? '' : raw).trim();
        if (!/^[0-9]{1,3}$/.test(text)) return NaN;
        const days = parseInt(text, 10);
        return days <= MAX_DAYS ? days : NaN;
    }

    // The camera list is rendered twice with the same element ids: in a hidden section
    // and in the settings dialog. getElementById returns the hidden copy, whose value is
    // stale, so prefer the settings dialog's own input and fall back to the old lookup.
    function retentionInput(cameraId) {
        const list = document.getElementById('modal-camera-list');
        const scoped = list && typeof list.querySelector === 'function'
            ? list.querySelector('[id="retention-' + cameraId + '"]')
            : null;
        return scoped || document.getElementById('retention-' + cameraId);
    }

    function showLists(html, both) {
        if (both) {
            const main = document.getElementById('camera-list');
            if (main) main.innerHTML = html;
        }
        const modal = document.getElementById('modal-camera-list');
        if (modal) modal.innerHTML = html;
        if (both && typeof window.updateSectionHeight === 'function') window.updateSectionHeight('cameras-content');
    }

    function send(url, payload, success, failure, both) {
        return fetch(url, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(payload)
        })
            .then(function (response) {
                if (!response.ok) throw new Error('Failed to update retention');
                return response.text();
            })
            .then(function (html) {
                showLists(html, both);
                notify('success', success);
            })
            .catch(function (error) {
                console.error('Error updating retention:', error);
                notify('error', failure + ': ' + error.message);
            });
    }

    window.updateRetention = function (cameraId) {
        const input = retentionInput(cameraId);
        const days = input ? parseDays(input.value) : NaN;
        if (Number.isNaN(days)) { notify('error', INVALID); return; }
        send('/api/cameras/update-retention', { id: cameraId, retention_days: days },
            'Retention period updated', 'Failed to update retention period', true);
    };

    window.setAllRetention = function () {
        const input = document.getElementById('retention-all');
        const days = input ? parseDays(input.value) : NaN;
        if (Number.isNaN(days)) { notify('error', INVALID); return; }
        send('/api/cameras/update-retention-all', { retention_days: days },
            'Retention period updated for all cameras', 'Failed to update retention for all cameras', true);
    };

    window.setAllRetentionFromModal = function () {
        const input = document.getElementById('modal-retention-all');
        const days = input ? parseDays(input.value) : NaN;
        if (Number.isNaN(days)) { notify('error', INVALID); return; }
        send('/api/cameras/update-retention-all', { retention_days: days },
            'Retention period updated for all cameras', 'Failed to update retention', false);
    };

    // Save shows once the number differs from the saved one, which is the input's default value.
    // It is not saved by itself, because a shorter time deletes recordings.
    function retentionEditor(target) {
        return target && typeof target.closest === 'function' && target.matches('input') ? target.closest('.camera-retention') : null;
    }
    document.addEventListener('input', function (event) {
        const editor = retentionEditor(event.target);
        if (editor) editor.classList.toggle('changed', event.target.value !== event.target.defaultValue);
    });
    document.addEventListener('keydown', function (event) {
        const editor = event.key === 'Enter' ? retentionEditor(event.target) : null;
        if (editor && editor.classList.contains('changed')) editor.querySelector('.btn-update').click();
    });
})();
