// Retention days as an optional maximum age (issue #14, CP5): 0 means no age limit.
(function () {
    'use strict';

    const MAX_DAYS = 365;
    const INVALID = 'Please enter a whole number of days from 0 to 365 (0 = no age limit)';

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

    // Reads the number, says so when it is not one that can be saved, and returns null then.
    function readDays(input) {
        const days = input ? parseDays(input.value) : NaN;
        if (!Number.isNaN(days)) return days;
        showError(INVALID);
        return null;
    }

    window.updateRetention = function (cameraId) {
        const days = readDays(retentionInput(cameraId));
        if (days !== null) changeRetention(days, cameraId);
    };

    window.updateSelectedRetention = function () {
        const input = document.getElementById('bulk-retention'), days = readDays(input);
        if (days === null || changeRetention(days, ...selectedCameraIds()) === false) return;
        input.value = '';
        input.closest('.camera-retention').classList.remove('changed');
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
