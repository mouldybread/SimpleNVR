// ESPHome settings. Turning the feature on or off applies at once. The encryption key is shown only on
// request, held in memory for at most 60 seconds, and never stored. All values enter the page through
// value and textContent only.
const ESPHOME_STATUS_URL = '/api/esphome/status';
const ESPHOME_SETTINGS_URL = '/api/esphome/settings';
const ESPHOME_KEY_URL = '/api/esphome/key';
const ESPHOME_REGENERATE_URL = '/api/esphome/regenerate-key';
const ESPHOME_RECHECK_MS = 3000;
const ESPHOME_CONFIRM_MS = 3000;
const ESPHOME_KEY_SHOW_MS = 60000;
const ESPHOME_MAX_ERROR_TEXT = 300;
const ESPHOME_KEY_PATTERN = /^[A-Za-z0-9+/]{43}=$/;
const ESPHOME_DISCOVERY_TEXT = {
    off: 'Off. Add the device in Home Assistant by host and port.',
    starting: 'Starting',
    announcing: 'Announcing on the network',
    failed: 'Not working on this network. Add the device in Home Assistant by host and port.'
};
let esphomeSession = 0;
let esphomeReadVersion = 0;
let esphomeKeyVersion = 0;
let esphomeRecheckTimer = null;
let esphomeBusy = false;
let esphomeStatus = null;
let esphomeKey = null;
let esphomeKeyTimer = null;
let esphomeArmed = false;
let esphomeArmTimer = null;

function esphomeById(id) { return document.getElementById(id); }

function esphomeSetText(id, text) {
    const node = esphomeById(id);
    if (node) node.textContent = text;
}

function esphomeDetail(id, label) {
    const row = uiNode('div', '', 'fact');
    row.appendChild(uiNode('span', label));
    const value = uiNode('span');
    value.id = id;
    row.appendChild(value);
    return row;
}

function clearESPHomeRecheck() {
    if (esphomeRecheckTimer !== null) clearTimeout(esphomeRecheckTimer);
    esphomeRecheckTimer = null;
}

function disarmESPHomeReplace() {
    if (esphomeArmTimer !== null) clearTimeout(esphomeArmTimer);
    esphomeArmTimer = null; esphomeArmed = false;
    const button = esphomeById('esphome-settings-replace-key');
    if (button) { button.textContent = 'Replace key'; button.classList.remove('confirm'); }
}

function esphomeRefreshButtons() {
    const ready = esphomeStatus !== null;
    const on = ready && esphomeStatus.enabled;
    const set = (id, disabled) => { const node = esphomeById(id); if (node) node.disabled = disabled; };
    set('esphome-settings-enabled', esphomeBusy || !ready);
    set('esphome-settings-show-key', esphomeBusy || !on);
    set('esphome-settings-copy-key', esphomeBusy || !on);
    set('esphome-settings-replace-key', esphomeBusy || !on);
    esphomeSetText('esphome-settings-show-key', esphomeKey !== null ? 'Hide key' : 'Show key');
}

function setESPHomeKeyText(text) {
    const node = esphomeById('esphome-settings-key');
    if (!node) return;
    node.textContent = text;
    node.style.display = text ? 'block' : 'none';
}

// Forgets the key and makes any key request still in flight a no-op.
function clearESPHomeKey() {
    if (esphomeKeyTimer !== null) clearTimeout(esphomeKeyTimer);
    esphomeKeyTimer = null;
    esphomeKeyVersion++;
    esphomeKey = null;
    setESPHomeKeyText('');
    esphomeRefreshButtons();
}

function showESPHomeKey(key) {
    if (esphomeKeyTimer !== null) clearTimeout(esphomeKeyTimer);
    esphomeKey = key;
    setESPHomeKeyText(key);
    esphomeKeyTimer = setTimeout(() => {
        esphomeKeyTimer = null;
        clearESPHomeKey();
        esphomeSetText('esphome-settings-status', 'Key hidden after 60 seconds.');
    }, ESPHOME_KEY_SHOW_MS);
    esphomeRefreshButtons();
}

function esphomeResetView() {
    ['esphome-settings-state', 'esphome-settings-name', 'esphome-settings-port', 'esphome-settings-clients', 'esphome-settings-discovery']
        .forEach(id => esphomeSetText(id, ''));
    const box = esphomeById('esphome-settings-enabled');
    if (box) box.checked = false;
    esphomeById('esphome-settings-details').hidden = true;
}

function createESPHomeSettingsModal() {
    const { modal, body, footer } = buildDialog('esphome-settings-modal', 'Home Assistant (ESPHome)', closeESPHomeSettings);
    body.id = 'esphome-settings-body';
    const toggle = uiSwitch('esphome-settings-enabled', 'Let Home Assistant control recording',
        'Works through the ESPHome integration and applies at once. Live video is not included; use go2rtc in Home Assistant for that.');
    const box = toggle.children[0];
    box.disabled = true;
    box.addEventListener('change', () => { setESPHomeEnabled(box.checked); });
    body.appendChild(toggle);
    body.appendChild(uiStatus('esphome-settings-state'));

    const details = uiNode('div');
    details.id = 'esphome-settings-details';
    const facts = uiNode('div', '', 'fact-list');
    facts.appendChild(esphomeDetail('esphome-settings-name', 'Device name'));
    facts.appendChild(esphomeDetail('esphome-settings-port', 'Port'));
    facts.appendChild(esphomeDetail('esphome-settings-clients', 'Connected clients'));
    facts.appendChild(esphomeDetail('esphome-settings-discovery', 'Discovery'));
    details.appendChild(facts);
    const section = uiNode('div', '', 'field');
    const head = uiNode('div', '', 'field-head');
    head.appendChild(uiNode('span', 'Encryption key'));
    head.appendChild(hintNode("In Home Assistant: Settings, Devices & services, Add integration, ESPHome. Enter this computer's address and the port above, then the key.", 'Encryption key'));
    section.appendChild(head);
    const key = uiNode('div', '', 'secret');
    key.id = 'esphome-settings-key'; key.style.display = 'none';
    section.appendChild(key);
    const actions = uiNode('div', '', 'dialog-actions');
    actions.appendChild(uiButton('esphome-settings-show-key', 'Show key', 'btn btn-small', toggleESPHomeKey));
    actions.appendChild(uiButton('esphome-settings-copy-key', 'Copy key', 'btn btn-small', copyESPHomeKey));
    actions.appendChild(uiButton('esphome-settings-replace-key', 'Replace key', 'btn btn-small btn-danger', replaceESPHomeKey));
    section.appendChild(actions);
    details.appendChild(section);
    body.appendChild(details);
    body.appendChild(uiStatus('esphome-settings-status'));
    footer(uiButton('esphome-settings-refresh', 'Refresh status', 'btn push', () => { readESPHomeStatus(false, 'Status refreshed.'); })).id = 'esphome-settings-footer';
    return modal;
}

function esphomeCheckStatus(data) {
    const valid = data && typeof data === 'object' && typeof data.enabled === 'boolean' && typeof data.running === 'boolean' &&
        Number.isInteger(data.clients) && data.clients >= 0 &&
        (data.name === undefined || typeof data.name === 'string') &&
        (data.port === undefined || Number.isInteger(data.port)) &&
        (data.discovery === undefined || typeof data.discovery === 'string');
    if (!valid) throw new Error('Unexpected response from the server');
    return data;
}

function esphomeErrorText(text, status) {
    const trimmed = String(text || '').trim();
    return trimmed ? trimmed.slice(0, ESPHOME_MAX_ERROR_TEXT) : 'HTTP ' + status;
}

function showESPHomeStatus(data, starting) {
    esphomeStatus = data;
    const box = esphomeById('esphome-settings-enabled');
    if (box) box.checked = data.enabled;
    esphomeById('esphome-settings-details').hidden = !data.enabled;
    let line;
    if (!data.enabled) line = '';
    else if (data.running) line = 'ESPHome is on and listening.';
    else if (starting) line = 'Starting...';
    else line = 'ESPHome is on, but the server is not listening. Port 6053 may be in use; check the server log.';
    esphomeSetText('esphome-settings-state', line);
    esphomeSetText('esphome-settings-name', data.name || '-');
    esphomeSetText('esphome-settings-port', data.running && data.port ? String(data.port) : '-');
    esphomeSetText('esphome-settings-clients', data.running ? String(data.clients) : '-');
    esphomeSetText('esphome-settings-discovery', data.running && data.discovery ? (ESPHOME_DISCOVERY_TEXT[data.discovery] || data.discovery) : '-');
    if (!data.enabled) { clearESPHomeKey(); disarmESPHomeReplace(); }
    esphomeRefreshButtons();
}

// A newer read or a close makes an older reply a no-op.
async function readESPHomeStatus(starting, message = null) {
    const session = esphomeSession, version = ++esphomeReadVersion;
    clearESPHomeRecheck();
    try {
        const response = await fetch(ESPHOME_STATUS_URL, { credentials: 'same-origin', cache: 'no-store' });
        if (!response.ok) throw new Error('HTTP ' + response.status);
        const data = esphomeCheckStatus(await response.json());
        if (session !== esphomeSession || version !== esphomeReadVersion) return null;
        showESPHomeStatus(data, starting);
        if (message !== null) esphomeSetText('esphome-settings-status', message);
        return data;
    } catch (error) {
        if (session === esphomeSession && version === esphomeReadVersion) esphomeSetText('esphome-settings-status', 'Unable to load ESPHome status: ' + error.message);
        return null;
    }
}

function scheduleESPHomeRecheck(session) {
    clearESPHomeRecheck();
    esphomeRecheckTimer = setTimeout(() => {
        esphomeRecheckTimer = null;
        if (session === esphomeSession) readESPHomeStatus(false, '');
    }, ESPHOME_RECHECK_MS);
}

async function setESPHomeEnabled(want) {
    const box = esphomeById('esphome-settings-enabled');
    if (esphomeBusy || esphomeStatus === null) { if (box && esphomeStatus) box.checked = esphomeStatus.enabled; return; }
    const session = esphomeSession;
    esphomeBusy = true;
    esphomeReadVersion++; clearESPHomeRecheck(); clearESPHomeKey(); disarmESPHomeReplace();
    esphomeSetText('esphome-settings-status', want ? 'Turning on...' : 'Turning off...');
    esphomeRefreshButtons();
    try {
        const response = await fetch(ESPHOME_SETTINGS_URL, {
            method: 'POST',
            credentials: 'same-origin',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ enabled: want })
        });
        const text = await response.text();
        if (!response.ok) throw new Error(esphomeErrorText(text, response.status));
        let data;
        try { data = esphomeCheckStatus(JSON.parse(text)); } catch (_) {
            if (session === esphomeSession) {
                esphomeStatus = null;
                esphomeSetText('esphome-settings-status', (want ? 'ESPHome turned on' : 'ESPHome turned off') + ', but the reply from the server could not be read. Use Refresh status to check.');
            }
            return;
        }
        if (session !== esphomeSession) return;
        showESPHomeStatus(data, true);
        esphomeSetText('esphome-settings-status', data.enabled ? 'ESPHome turned on.' : 'ESPHome turned off. Home Assistant is disconnected.');
        if (data.enabled && !data.running) scheduleESPHomeRecheck(session);
    } catch (error) {
        if (session === esphomeSession) {
            if (box && esphomeStatus) box.checked = esphomeStatus.enabled;
            esphomeSetText('esphome-settings-status', 'Not changed: ' + error.message);
        }
    } finally {
        esphomeBusy = false;
        esphomeRefreshButtons();
    }
}

// Fetches the key for one use. Returns null when the request failed, or when the modal closed or the
// key was cleared while it was in flight.
async function loadESPHomeKey() {
    const session = esphomeSession, version = ++esphomeKeyVersion;
    esphomeBusy = true;
    esphomeRefreshButtons();
    esphomeSetText('esphome-settings-status', 'Reading the key...');
    try {
        const response = await fetch(ESPHOME_KEY_URL, { credentials: 'same-origin', cache: 'no-store' });
        if (!response.ok) throw new Error(esphomeErrorText(await response.text(), response.status));
        const data = await response.json();
        if (!data || typeof data.key !== 'string' || !ESPHOME_KEY_PATTERN.test(data.key)) throw new Error('Unexpected response from the server');
        if (session !== esphomeSession || version !== esphomeKeyVersion) return null;
        return data.key;
    } catch (error) {
        if (session === esphomeSession) esphomeSetText('esphome-settings-status', 'Unable to read the key: ' + error.message);
        return null;
    } finally {
        esphomeBusy = false;
        esphomeRefreshButtons();
    }
}

async function toggleESPHomeKey() {
    if (esphomeBusy) return;
    if (esphomeKey !== null) { clearESPHomeKey(); esphomeSetText('esphome-settings-status', ''); return; }
    if (esphomeStatus === null || !esphomeStatus.enabled) return;
    const key = await loadESPHomeKey();
    if (key === null) return;
    showESPHomeKey(key);
    esphomeSetText('esphome-settings-status', 'The key is hidden again after 60 seconds.');
}

// Copies without showing the key when it is hidden. Without a clipboard (plain http) the key is shown
// so it can be selected by hand.
async function copyESPHomeKey() {
    if (esphomeBusy || esphomeStatus === null || !esphomeStatus.enabled) return;
    const session = esphomeSession;
    const canCopy = typeof navigator !== 'undefined' && navigator && navigator.clipboard && typeof navigator.clipboard.writeText === 'function';
    let key = esphomeKey, fetched = false;
    if (key === null) {
        key = await loadESPHomeKey();
        if (key === null) return;
        fetched = true;
    }
    const reveal = message => {
        if (session !== esphomeSession) return;
        if (fetched) showESPHomeKey(key);
        esphomeSetText('esphome-settings-status', message);
    };
    if (!canCopy) { reveal('Copying is not available on this connection (it needs HTTPS or localhost). Select the key and copy it by hand.'); key = null; return; }
    try {
        await navigator.clipboard.writeText(key);
        if (session === esphomeSession) esphomeSetText('esphome-settings-status', 'Key copied. Your clipboard keeps it until you copy something else.');
    } catch (_) {
        reveal('The browser refused to copy. Select the key and copy it by hand.');
    }
    key = null;
}

// Two clicks, like the other destructive buttons. Replacing the key disconnects Home Assistant until
// the new key is entered there.
async function replaceESPHomeKey() {
    const button = esphomeById('esphome-settings-replace-key');
    if (!button || esphomeBusy || esphomeStatus === null || !esphomeStatus.enabled) return;
    if (!esphomeArmed) {
        esphomeArmed = true;
        button.textContent = 'Click again to confirm'; button.classList.add('confirm');
        esphomeArmTimer = setTimeout(disarmESPHomeReplace, ESPHOME_CONFIRM_MS);
        esphomeSetText('esphome-settings-status', 'Replacing the key disconnects Home Assistant until you enter the new key there.');
        return;
    }
    disarmESPHomeReplace();
    clearESPHomeKey();
    const session = esphomeSession, version = esphomeKeyVersion;
    esphomeBusy = true;
    esphomeRefreshButtons();
    esphomeSetText('esphome-settings-status', 'Replacing the key...');
    try {
        const response = await fetch(ESPHOME_REGENERATE_URL, {
            method: 'POST',
            credentials: 'same-origin',
            headers: { 'Content-Type': 'application/json' },
            body: '{}'
        });
        const text = await response.text();
        if (!response.ok) throw new Error(esphomeErrorText(text, response.status));
        let data;
        try {
            data = JSON.parse(text);
            if (!data || data.success !== true || typeof data.key !== 'string' || !ESPHOME_KEY_PATTERN.test(data.key) || !Number.isInteger(data.disconnected)) throw new Error('bad');
        } catch (_) {
            if (session === esphomeSession) esphomeSetText('esphome-settings-status', 'A new key was saved, but the reply from the server could not be read. Use Show key to read it.');
            return;
        }
        if (session !== esphomeSession) return;
        const closed = data.disconnected + (data.disconnected === 1 ? ' connection' : ' connections') + ' closed';
        if (version === esphomeKeyVersion) {
            showESPHomeKey(data.key);
            esphomeSetText('esphome-settings-status', 'New key saved. ' + closed + '. Enter the new key in Home Assistant. It is hidden again after 60 seconds.');
        } else {
            esphomeSetText('esphome-settings-status', 'New key saved. ' + closed + '. Use Show key to read it.');
        }
        readESPHomeStatus(false, null);
    } catch (error) {
        if (session === esphomeSession) esphomeSetText('esphome-settings-status', 'Key not replaced: ' + error.message);
    } finally {
        esphomeBusy = false;
        esphomeRefreshButtons();
    }
}

function openESPHomeSettings() {
    esphomeSession++;
    const modal = esphomeById('esphome-settings-modal') || createESPHomeSettingsModal();
    esphomeStatus = null;
    clearESPHomeKey(); disarmESPHomeReplace(); esphomeResetView();
    modal.classList.add('active'); modal.style.display = 'block';
    esphomeSetText('esphome-settings-status', 'Loading...');
    esphomeRefreshButtons();
    readESPHomeStatus(false, '');
}

function closeESPHomeSettings() {
    esphomeSession++; esphomeReadVersion++;
    clearESPHomeRecheck(); clearESPHomeKey(); disarmESPHomeReplace();
    const modal = esphomeById('esphome-settings-modal');
    if (!modal) return;
    modal.classList.remove('active'); modal.style.display = 'none';
}

// The key must not stay in the page when the tab is hidden or the page is left.
if (typeof document.addEventListener === 'function') {
    document.addEventListener('visibilitychange', () => { if (document.hidden || document.visibilityState === 'hidden') clearESPHomeKey(); });
}
if (typeof window !== 'undefined' && window && typeof window.addEventListener === 'function') {
    window.addEventListener('pagehide', clearESPHomeKey);
    window.addEventListener('beforeunload', clearESPHomeKey);
}
