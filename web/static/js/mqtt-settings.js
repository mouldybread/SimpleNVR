// MQTT event settings. Saving applies at once: the server reconnects with the new values.
// All values enter the page through value and textContent only.
const MQTT_SETTINGS_URL = '/api/mqtt/settings';
const MQTT_RECHECK_MS = 3000;
const MQTT_MAX_ERROR_TEXT = 300;
let mqttSettingsSession = 0;
let mqttSettingsReadVersion = 0;
let mqttSettingsRecheckTimer = null;
let mqttSettingsBusy = false;

function mqttNode(tag, text = '', css = '') {
    const node = document.createElement(tag);
    node.textContent = String(text);
    if (css) node.style.cssText = css;
    return node;
}

function mqttById(id) { return document.getElementById(id); }

function mqttSetText(id, text) {
    const node = mqttById(id);
    if (node) node.textContent = text;
}

function mqttInput(type, properties = {}) {
    const input = document.createElement('input');
    input.type = type;
    Object.keys(properties).forEach(key => { input[key] = properties[key]; });
    return input;
}

function mqttField(id, label, input, hint = '') {
    const row = mqttNode('div', '', 'margin: 12px 0;');
    const title = mqttNode('label', label, 'display: block; margin-bottom: 4px;');
    title.htmlFor = id;
    input.id = id;
    row.appendChild(title); row.appendChild(input);
    if (hint) row.appendChild(mqttNode('div', hint, 'color: #888; font-size: 12px; margin-top: 3px;'));
    return row;
}

function mqttCheckbox(id, label) {
    const row = mqttNode('div', '', 'margin: 12px 0;');
    const box = mqttInput('checkbox');
    box.id = id;
    const title = mqttNode('label', label, 'margin-left: 8px;');
    title.htmlFor = id;
    row.appendChild(box); row.appendChild(title);
    return row;
}

function clearMQTTRecheck() {
    if (mqttSettingsRecheckTimer !== null) clearTimeout(mqttSettingsRecheckTimer);
    mqttSettingsRecheckTimer = null;
}

function mqttClearPasswordInput() {
    const password = mqttById('mqtt-settings-password');
    if (password) password.value = '';
}

function mqttClearSecrets() {
    mqttClearPasswordInput();
    const clear = mqttById('mqtt-settings-clear-password');
    if (clear) clear.checked = false;
}

function updateMQTTHint() {
    const field = mqttById('mqtt-settings-topic-prefix');
    const prefix = field && field.value.trim() ? field.value.trim() : '<prefix>';
    mqttSetText('mqtt-settings-topic-hint', `Subscribes to ${prefix}/+/event. A message on ${prefix}/<camera name>/event logs an event for that camera; the camera name must match exactly.`);
}

function createMQTTSettingsModal() {
    const modal = document.createElement('div');
    modal.id = 'mqtt-settings-modal'; modal.className = 'modal';
    const content = document.createElement('div');
    content.className = 'modal-content';
    content.style.cssText = 'width: fit-content !important; max-width: 560px !important; height: auto !important; max-height: 90vh; overflow-y: auto; padding: 20px;';
    const close = mqttNode('span', '\u00d7'); close.className = 'close';
    close.addEventListener('click', closeMQTTSettings);
    content.appendChild(close);
    content.appendChild(mqttNode('h2', 'MQTT Settings'));
    content.appendChild(mqttNode('p', 'A message published to the broker as <prefix>/<camera name>/event logs an event for that camera, and starts a clip on cameras in event-based mode. Saving applies at once; no restart is needed.', 'color: #ccc; margin: 10px 0;'));
    content.appendChild(mqttCheckbox('mqtt-settings-enabled', 'Enabled'));
    content.appendChild(mqttField('mqtt-settings-broker', 'Broker address', mqttInput('text', {placeholder: 'tcp://host:1883 or ssl://host:8883', autocomplete: 'off', spellcheck: false}), 'ssl:// uses the system certificate store; a broker with a self-signed certificate cannot connect.'));
    content.appendChild(mqttField('mqtt-settings-username', 'Username (optional)', mqttInput('text', {autocomplete: 'off', spellcheck: false, maxLength: 256})));
    content.appendChild(mqttField('mqtt-settings-password', 'Password (optional)', mqttInput('password', {autocomplete: 'new-password', maxLength: 256})));
    content.appendChild(mqttNode('p', '', 'color: #ccc; margin: 4px 0;')); content.lastChild.id = 'mqtt-settings-password-state';
    content.appendChild(mqttCheckbox('mqtt-settings-clear-password', 'Clear saved password'));
    const prefix = mqttInput('text', {autocomplete: 'off', spellcheck: false, maxLength: 128});
    prefix.addEventListener('input', updateMQTTHint);
    content.appendChild(mqttField('mqtt-settings-topic-prefix', 'Topic prefix', prefix));
    content.appendChild(mqttNode('p', '', 'color: #888; font-size: 12px; margin: 4px 0;')); content.lastChild.id = 'mqtt-settings-topic-hint';
    content.appendChild(mqttField('mqtt-settings-duration', 'Default clip duration (seconds, 1 to 3600)', mqttInput('number', {min: '1', max: '3600', step: '1'}), 'Used when a message does not give its own duration.'));
    const connection = mqttNode('p', '', 'color: #ccc; margin: 12px 0 4px 0; font-weight: bold;');
    connection.id = 'mqtt-settings-connection'; connection.setAttribute('aria-live', 'polite');
    content.appendChild(connection);
    const status = mqttNode('p', '', 'color: #ccc; margin: 4px 0 10px 0; min-height: 1.4em;');
    status.id = 'mqtt-settings-status'; status.setAttribute('aria-live', 'polite');
    content.appendChild(status);
    const save = mqttNode('button', 'Save');
    save.id = 'mqtt-settings-save'; save.type = 'button'; save.className = 'btn btn-primary';
    save.addEventListener('click', saveMQTTSettings);
    const refresh = mqttNode('button', 'Refresh status', 'margin-left: 8px;');
    refresh.id = 'mqtt-settings-refresh'; refresh.type = 'button'; refresh.className = 'btn btn-small';
    refresh.addEventListener('click', () => { readMQTTSettings(false, false, 'Status refreshed.'); });
    content.appendChild(save); content.appendChild(refresh);
    modal.appendChild(content);
    modal.addEventListener('click', event => { if (event.target === modal) closeMQTTSettings(); });
    document.body.appendChild(modal);
    return modal;
}

function mqttCheckResponse(data) {
    const valid = data && typeof data === 'object' && typeof data.enabled === 'boolean' && typeof data.broker === 'string' &&
        typeof data.username === 'string' && typeof data.password_set === 'boolean' && typeof data.topic_prefix === 'string' &&
        Number.isInteger(data.default_duration_seconds) && typeof data.connected === 'boolean';
    if (!valid) throw new Error('Unexpected response from the server');
    return data;
}

function applyMQTTForm(data) {
    mqttById('mqtt-settings-enabled').checked = data.enabled;
    mqttById('mqtt-settings-broker').value = data.broker;
    mqttById('mqtt-settings-username').value = data.username;
    mqttById('mqtt-settings-password').value = '';
    mqttById('mqtt-settings-clear-password').checked = false;
    mqttById('mqtt-settings-topic-prefix').value = data.topic_prefix;
    mqttById('mqtt-settings-duration').value = String(data.default_duration_seconds);
    mqttSetText('mqtt-settings-password-state', data.password_set ? 'A password is saved. Leave the box empty to keep it.' : 'No password is saved.');
    updateMQTTHint();
}

function showMQTTConnection(data, connecting) {
    let text;
    if (!data.enabled) text = 'MQTT is disabled.';
    else if (data.connected) text = 'Connected to the broker.';
    else if (connecting) text = 'Connecting...';
    else text = 'Not connected. Check the broker address, credentials and the server log.';
    mqttSetText('mqtt-settings-connection', text);
}

// Reads the saved settings. form=true also fills the form; otherwise only the connection line changes,
// so unsaved edits survive a status refresh. A newer read or a close makes an older reply a no-op.
async function readMQTTSettings(form, connecting, message = null) {
    const session = mqttSettingsSession, version = ++mqttSettingsReadVersion;
    clearMQTTRecheck();
    try {
        const response = await fetch(MQTT_SETTINGS_URL, { credentials: 'same-origin', cache: 'no-store' });
        if (!response.ok) throw new Error('HTTP ' + response.status);
        const data = mqttCheckResponse(await response.json());
        if (session !== mqttSettingsSession || version !== mqttSettingsReadVersion) return null;
        if (form) applyMQTTForm(data);
        showMQTTConnection(data, connecting);
        if (message !== null) mqttSetText('mqtt-settings-status', message);
        return data;
    } catch (error) {
        if (session === mqttSettingsSession && version === mqttSettingsReadVersion) mqttSetText('mqtt-settings-status', 'Unable to load MQTT settings: ' + error.message);
        return null;
    }
}

function scheduleMQTTRecheck(session) {
    clearMQTTRecheck();
    mqttSettingsRecheckTimer = setTimeout(() => {
        mqttSettingsRecheckTimer = null;
        if (session === mqttSettingsSession) readMQTTSettings(false, false, '');
    }, MQTT_RECHECK_MS);
}

// Mirrors the server's checks as a convenience; the server stays the authority.
function mqttBuildRequest() {
    const enabled = mqttById('mqtt-settings-enabled').checked;
    const broker = mqttById('mqtt-settings-broker').value.trim();
    const username = mqttById('mqtt-settings-username').value;
    const password = mqttById('mqtt-settings-password').value;
    const clear = mqttById('mqtt-settings-clear-password').checked;
    const prefix = mqttById('mqtt-settings-topic-prefix').value.trim();
    const durationText = mqttById('mqtt-settings-duration').value.trim();
    if (enabled && !broker) return { error: 'Enter the broker address, or untick Enabled.' };
    if (!prefix) return { error: 'Enter a topic prefix, for example camera.' };
    if (!/^[0-9]+$/.test(durationText) || Number(durationText) < 1 || Number(durationText) > 3600) return { error: 'Default duration must be a whole number of seconds from 1 to 3600.' };
    if (password && clear) return { error: 'Enter a new password or tick Clear saved password, not both.' };
    return { body: { enabled, broker, username, password, topic_prefix: prefix, default_duration_seconds: Number(durationText), clear_password: clear } };
}

function mqttErrorText(text, status) {
    const trimmed = String(text || '').trim();
    return trimmed ? trimmed.slice(0, MQTT_MAX_ERROR_TEXT) : 'HTTP ' + status;
}

async function saveMQTTSettings() {
    if (mqttSettingsBusy) return;
    const request = mqttBuildRequest();
    if (request.error) { mqttSetText('mqtt-settings-status', request.error); return; }
    const session = mqttSettingsSession;
    mqttSettingsBusy = true;
    const button = mqttById('mqtt-settings-save');
    if (button) button.disabled = true;
    mqttSettingsReadVersion++; clearMQTTRecheck();
    mqttSetText('mqtt-settings-status', 'Saving...');
    try {
        const response = await fetch(MQTT_SETTINGS_URL, {
            method: 'POST',
            credentials: 'same-origin',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(request.body)
        });
        const text = await response.text();
        if (!response.ok) throw new Error(mqttErrorText(text, response.status));
        let data;
        try { data = mqttCheckResponse(JSON.parse(text)); } catch (_) {
            if (session === mqttSettingsSession) {
                mqttClearPasswordInput();
                mqttSetText('mqtt-settings-status', 'Saved, but the reply from the server could not be read. Use Refresh status to check the connection.');
            }
            return;
        }
        if (session !== mqttSettingsSession) return;
        applyMQTTForm(data);
        showMQTTConnection(data, true);
        mqttSetText('mqtt-settings-status', 'Saved. Checking the connection...');
        scheduleMQTTRecheck(session);
    } catch (error) {
        if (session === mqttSettingsSession) {
            mqttClearPasswordInput();
            mqttSetText('mqtt-settings-status', 'Not saved: ' + error.message);
        }
    } finally {
        mqttSettingsBusy = false;
        const again = mqttById('mqtt-settings-save');
        if (again) again.disabled = false;
    }
}

function openMQTTSettings() {
    mqttSettingsSession++;
    const modal = mqttById('mqtt-settings-modal') || createMQTTSettingsModal();
    modal.classList.add('active'); modal.style.display = 'block';
    mqttSetText('mqtt-settings-status', 'Loading...');
    readMQTTSettings(true, false, '');
}

function closeMQTTSettings() {
    mqttSettingsSession++; mqttSettingsReadVersion++;
    clearMQTTRecheck();
    mqttClearSecrets();
    const modal = mqttById('mqtt-settings-modal');
    if (!modal) return;
    modal.classList.remove('active'); modal.style.display = 'none';
}
