// MQTT event settings. Saving applies at once: the server reconnects with the new values.
// All values enter the page through value and textContent only.
const MQTT_SETTINGS_URL = '/api/mqtt/settings';
const MQTT_RECHECK_MS = 3000;
const MQTT_CONFIRM_MS = 3000;
const MQTT_MAX_ERROR_TEXT = 300;
let mqttSettingsSession = 0;
let mqttSettingsReadVersion = 0;
let mqttSettingsRecheckTimer = null;
let mqttSettingsBusy = false;
let mqttSavedSettings = null;
let mqttClearArmed = false;
let mqttClearTimer = null;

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
    input.style.cssText = type === 'checkbox'
        ? 'accent-color: var(--accent); cursor: pointer;'
        : 'width: 100%; box-sizing: border-box; margin: 0; padding: 8px;';
    Object.keys(properties).forEach(key => { input[key] = properties[key]; });
    return input;
}

function mqttField(id, label, input) {
    const cell = mqttNode('div', '', 'flex: 1 1 0; min-width: 0;');
    const title = mqttNode('label', label, 'display: block; margin-bottom: 3px; font-size: 13px; color: var(--text-2);');
    title.htmlFor = id;
    input.id = id;
    cell.appendChild(title); cell.appendChild(input);
    return cell;
}

function mqttRow(...cells) {
    const row = mqttNode('div', '', 'display: flex; gap: 12px; margin: 8px 0; align-items: flex-end;');
    cells.forEach(cell => row.appendChild(cell));
    return row;
}

function mqttCheckbox(id, label) {
    const row = mqttNode('div', '', 'margin: 4px 0;');
    const box = mqttInput('checkbox');
    box.id = id;
    const title = mqttNode('label', label, 'margin-left: 8px;');
    title.htmlFor = id;
    row.appendChild(box); row.appendChild(title);
    return row;
}

function mqttHint(id, css) {
    const node = mqttNode('p', '', css);
    node.id = id;
    return node;
}

function clearMQTTRecheck() {
    if (mqttSettingsRecheckTimer !== null) clearTimeout(mqttSettingsRecheckTimer);
    mqttSettingsRecheckTimer = null;
}

function disarmMQTTClear() {
    if (mqttClearTimer !== null) clearTimeout(mqttClearTimer);
    mqttClearTimer = null; mqttClearArmed = false;
    const button = mqttById('mqtt-settings-clear-password');
    if (button) { button.textContent = 'Clear saved password'; button.classList.remove('confirm'); }
}

function mqttClearPasswordInput() {
    const password = mqttById('mqtt-settings-password');
    if (password) password.value = '';
}

function mqttClearSecrets() {
    mqttClearPasswordInput();
    disarmMQTTClear();
}

function mqttRefreshButtons() {
    const save = mqttById('mqtt-settings-save');
    if (save) save.disabled = mqttSettingsBusy;
    const clear = mqttById('mqtt-settings-clear-password');
    if (clear) clear.disabled = mqttSettingsBusy || !(mqttSavedSettings && mqttSavedSettings.password_set);
}

function updateMQTTHint() {
    const field = mqttById('mqtt-settings-topic-prefix');
    const prefix = field && field.value.trim() ? field.value.trim() : '<prefix>';
    mqttSetText('mqtt-settings-topic-hint', `Subscribes to ${prefix}/+/event. Publish to ${prefix}/<camera name>/event using the exact camera name.`);
}

function createMQTTSettingsModal() {
    const modal = document.createElement('div');
    modal.id = 'mqtt-settings-modal'; modal.className = 'modal';
    const content = document.createElement('div');
    content.className = 'modal-content';
    content.style.cssText = 'display: flex; flex-direction: column; box-sizing: border-box; width: 94vw !important; max-width: 560px !important; height: auto !important; max-height: 96vh; margin: 2vh auto !important; padding: 16px 20px;';

    const header = mqttNode('div', '', 'display: flex; justify-content: space-between; align-items: center; flex: 0 0 auto;');
    header.appendChild(mqttNode('h2', 'MQTT Settings', 'margin: 0 0 6px 0;'));
    const close = mqttNode('span', '\u00d7', 'cursor: pointer; font-size: 26px; line-height: 1; padding: 0 4px;');
    close.className = 'close'; close.addEventListener('click', closeMQTTSettings);
    header.appendChild(close);
    content.appendChild(header);

    const body = mqttNode('div', '', 'flex: 1 1 auto; min-height: 0; overflow-y: auto; padding-right: 4px;');
    body.id = 'mqtt-settings-body';
    body.appendChild(mqttNode('p', 'Messages on <prefix>/<camera name>/event log an event for that camera. Saving applies at once.', 'color: var(--text-2); margin: 4px 0 8px 0; font-size: 13px;'));
    body.appendChild(mqttCheckbox('mqtt-settings-enabled', 'Enabled'));
    body.appendChild(mqttRow(mqttField('mqtt-settings-broker', 'Broker address', mqttInput('text', {placeholder: 'tcp://host:1883 or ssl://host:8883', autocomplete: 'off', spellcheck: false}))));
    body.appendChild(mqttNode('p', 'ssl:// uses the system certificate store; self-signed brokers are not supported.', 'color: var(--text-6); font-size: 12px; margin: 0 0 6px 0;'));
    body.appendChild(mqttNode('div', 'Credentials (optional)', 'font-size: 13px; color: var(--text-2); margin-top: 10px;'));
    body.appendChild(mqttRow(
        mqttField('mqtt-settings-username', 'Username', mqttInput('text', {autocomplete: 'off', spellcheck: false, maxLength: 256})),
        mqttField('mqtt-settings-password', 'Password', mqttInput('password', {autocomplete: 'new-password', maxLength: 256}))));
    const stateRow = mqttNode('div', '', 'display: flex; align-items: center; gap: 10px; margin: 2px 0 6px 0;');
    stateRow.appendChild(mqttHint('mqtt-settings-password-state', 'flex: 1; margin: 0; font-size: 12px; color: var(--text-4);'));
    const clear = mqttNode('button', 'Clear saved password', 'margin: 0; padding: 5px 10px; font-size: 13px; white-space: nowrap;');
    clear.id = 'mqtt-settings-clear-password'; clear.type = 'button'; clear.className = 'btn btn-danger'; clear.disabled = true;
    clear.addEventListener('click', clearMQTTPassword);
    stateRow.appendChild(clear);
    body.appendChild(stateRow);
    const prefix = mqttInput('text', {autocomplete: 'off', spellcheck: false, maxLength: 128});
    prefix.addEventListener('input', updateMQTTHint);
    body.appendChild(mqttRow(
        mqttField('mqtt-settings-topic-prefix', 'Topic prefix', prefix),
        mqttField('mqtt-settings-duration', 'Default clip length (s, 1-3600)', mqttInput('number', {min: '1', max: '3600', step: '1'}))));
    body.appendChild(mqttHint('mqtt-settings-topic-hint', 'color: var(--text-6); font-size: 12px; margin: 0 0 6px 0;'));
    const connection = mqttHint('mqtt-settings-connection', 'color: var(--text-2); margin: 8px 0 2px 0; font-weight: bold;');
    connection.setAttribute('aria-live', 'polite');
    body.appendChild(connection);
    const status = mqttHint('mqtt-settings-status', 'color: var(--text-2); margin: 2px 0 4px 0; min-height: 1.4em; font-size: 13px;');
    status.setAttribute('aria-live', 'polite');
    body.appendChild(status);
    content.appendChild(body);

    const footer = mqttNode('div', '', 'display: flex; align-items: center; gap: 8px; flex: 0 0 auto; padding-top: 10px; margin-top: 6px; border-top: 1px solid var(--border);');
    footer.id = 'mqtt-settings-footer';
    // Both footer buttons share one size so they line up; only the border colour differs.
    const footerButton = 'margin: 0; padding: 8px 16px; font-size: 14px; line-height: 1.2; box-sizing: border-box; ';
    const save = mqttNode('button', 'Save', footerButton + 'border: 1px solid transparent;');
    save.id = 'mqtt-settings-save'; save.type = 'button'; save.className = 'btn btn-primary';
    save.addEventListener('click', saveMQTTSettings);
    const refresh = mqttNode('button', 'Refresh status', footerButton + 'border: 1px solid var(--border-control);');
    refresh.id = 'mqtt-settings-refresh'; refresh.type = 'button'; refresh.className = 'btn btn-small';
    refresh.addEventListener('click', () => { readMQTTSettings(false, false, 'Status refreshed.'); });
    footer.appendChild(save); footer.appendChild(refresh);
    content.appendChild(footer);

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

// Remembers what the server last reported and refreshes the password line and buttons.
function showMQTTSaved(data) {
    mqttSavedSettings = data;
    mqttSetText('mqtt-settings-password-state', data.password_set ? 'A password is saved. Leave the box empty to keep it.' : 'No password is saved.');
    if (!data.password_set) disarmMQTTClear();
    mqttRefreshButtons();
}

function applyMQTTForm(data) {
    mqttById('mqtt-settings-enabled').checked = data.enabled;
    mqttById('mqtt-settings-broker').value = data.broker;
    mqttById('mqtt-settings-username').value = data.username;
    mqttById('mqtt-settings-password').value = '';
    mqttById('mqtt-settings-topic-prefix').value = data.topic_prefix;
    mqttById('mqtt-settings-duration').value = String(data.default_duration_seconds);
    showMQTTSaved(data);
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
        if (form) applyMQTTForm(data); else showMQTTSaved(data);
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
    const prefix = mqttById('mqtt-settings-topic-prefix').value.trim();
    const durationText = mqttById('mqtt-settings-duration').value.trim();
    if (enabled && !broker) return { error: 'Enter the broker address, or untick Enabled.' };
    if (!prefix) return { error: 'Enter a topic prefix, for example camera.' };
    if (!/^[0-9]+$/.test(durationText) || Number(durationText) < 1 || Number(durationText) > 3600) return { error: 'Default duration must be a whole number of seconds from 1 to 3600.' };
    return { body: { enabled, broker, username, password, topic_prefix: prefix, default_duration_seconds: Number(durationText), clear_password: false } };
}

function mqttErrorText(text, status) {
    const trimmed = String(text || '').trim();
    return trimmed ? trimmed.slice(0, MQTT_MAX_ERROR_TEXT) : 'HTTP ' + status;
}

// One request at a time. form=true refills the form from the reply (Save); form=false leaves
// unsaved edits alone and only updates the saved state (Clear saved password).
async function postMQTTSettings(body, options) {
    if (mqttSettingsBusy) return;
    const session = mqttSettingsSession;
    mqttSettingsBusy = true;
    mqttRefreshButtons();
    mqttSettingsReadVersion++; clearMQTTRecheck();
    mqttSetText('mqtt-settings-status', options.working);
    try {
        const response = await fetch(MQTT_SETTINGS_URL, {
            method: 'POST',
            credentials: 'same-origin',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(body)
        });
        const text = await response.text();
        if (!response.ok) throw new Error(mqttErrorText(text, response.status));
        let data;
        try { data = mqttCheckResponse(JSON.parse(text)); } catch (_) {
            if (session === mqttSettingsSession) {
                mqttClearPasswordInput();
                mqttSetText('mqtt-settings-status', options.done.replace(/\.$/, '') + ', but the reply from the server could not be read. Use Refresh status to check the connection.');
            }
            return;
        }
        if (session !== mqttSettingsSession) return;
        if (options.form) applyMQTTForm(data); else showMQTTSaved(data);
        showMQTTConnection(data, true);
        mqttSetText('mqtt-settings-status', options.done + ' Checking the connection...');
        scheduleMQTTRecheck(session);
    } catch (error) {
        if (session === mqttSettingsSession) {
            mqttClearPasswordInput();
            mqttSetText('mqtt-settings-status', options.failed + ': ' + error.message);
        }
    } finally {
        mqttSettingsBusy = false;
        mqttRefreshButtons();
    }
}

async function saveMQTTSettings() {
    if (mqttSettingsBusy) return;
    const request = mqttBuildRequest();
    if (request.error) { mqttSetText('mqtt-settings-status', request.error); return; }
    await postMQTTSettings(request.body, { form: true, working: 'Saving...', done: 'Saved.', failed: 'Not saved' });
}

// Two clicks, like the other destructive buttons: the first arms, the second sends. It sends the
// last saved values with the password removed, so edits that are not saved yet are neither
// saved nor lost.
async function clearMQTTPassword() {
    const button = mqttById('mqtt-settings-clear-password');
    if (!button || mqttSettingsBusy || !mqttSavedSettings || !mqttSavedSettings.password_set) return;
    if (!mqttClearArmed) {
        mqttClearArmed = true;
        button.textContent = 'Click again to confirm'; button.classList.add('confirm');
        mqttClearTimer = setTimeout(disarmMQTTClear, MQTT_CONFIRM_MS);
        return;
    }
    disarmMQTTClear();
    mqttClearPasswordInput();
    const saved = mqttSavedSettings;
    await postMQTTSettings({
        enabled: saved.enabled, broker: saved.broker, username: saved.username, password: '',
        topic_prefix: saved.topic_prefix, default_duration_seconds: saved.default_duration_seconds, clear_password: true
    }, { form: false, working: 'Clearing...', done: 'Password cleared.', failed: 'Not cleared' });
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
