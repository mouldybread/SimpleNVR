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

function mqttById(id) { return document.getElementById(id); }

function mqttSetText(id, text) {
    const node = mqttById(id);
    if (node) node.textContent = text;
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
    if (!clear) return;
    clear.hidden = !(mqttSavedSettings && mqttSavedSettings.password_set);
    clear.disabled = mqttSettingsBusy || clear.hidden;
}

function updateMQTTHint() {
    const field = mqttById('mqtt-settings-topic-prefix');
    const prefix = field && field.value.trim() ? field.value.trim() : '<prefix>';
    mqttSetText('mqtt-settings-topic-hint', `Subscribes to ${prefix}/+/event. Publish to ${prefix}/<camera name>/event using the exact camera name.`);
}

function createMQTTSettingsModal() {
    const { modal, body, footer } = buildDialog('mqtt-settings-modal', 'MQTT', closeMQTTSettings);
    body.id = 'mqtt-settings-body';
    body.appendChild(uiSwitch('mqtt-settings-enabled', 'Log events from MQTT', 'A message for a camera adds an event to the event log. Changes apply when you save.'));
    body.appendChild(uiStatus('mqtt-settings-connection'));
    body.appendChild(uiField('mqtt-settings-broker', 'Broker address',
        uiInput('text', { placeholder: 'tcp://host:1883 or ssl://host:8883', autocomplete: 'off', spellcheck: false }),
        { hint: 'ssl:// checks the broker against the certificates of the system. Self-signed brokers are not supported.' }));
    body.appendChild(uiFieldRow(
        uiField('mqtt-settings-username', 'Username', uiInput('text', { placeholder: 'Optional', autocomplete: 'off', spellcheck: false, maxLength: 256 })),
        uiField('mqtt-settings-password', 'Password', uiInput('password', { placeholder: 'Optional', autocomplete: 'new-password', maxLength: 256 }))));
    const saved = uiNode('div', '', 'field field-control');
    const state = uiNode('span', '', 'field-note');
    state.id = 'mqtt-settings-password-state';
    saved.appendChild(state);
    const clear = uiButton('mqtt-settings-clear-password', 'Clear saved password', 'btn btn-small btn-danger', clearMQTTPassword);
    clear.disabled = true; clear.hidden = true;
    saved.appendChild(clear);
    body.appendChild(saved);
    const prefix = uiInput('text', { autocomplete: 'off', spellcheck: false, maxLength: 128 });
    prefix.addEventListener('input', updateMQTTHint);
    body.appendChild(uiFieldRow(
        uiField('mqtt-settings-topic-prefix', 'Topic prefix', prefix, { hint: ' ', hintId: 'mqtt-settings-topic-hint' }),
        uiField('mqtt-settings-duration', 'Default clip length', uiInput('number', { min: '1', max: '3600', step: '1' }),
            { unit: 'seconds', hint: '1 to 3600. Used when the message does not say how long the event lasts.' })));
    body.appendChild(uiStatus('mqtt-settings-status'));
    footer(
        uiButton('mqtt-settings-refresh', 'Refresh status', 'btn push', () => { readMQTTSettings(false, false, 'Status refreshed.'); }),
        uiButton('mqtt-settings-save', 'Save', 'btn btn-primary', saveMQTTSettings)
    ).id = 'mqtt-settings-footer';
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
    if (!data.enabled) text = '';
    else if (data.connected && data.subscription_status === 'subscribed' && data.subscribed) text = 'Connected and subscribed to events.';
    else if (data.connected && data.subscription_status === 'refused') text = 'Connected, but the broker refused the event subscription. Check topic permissions.';
    else if (data.connected && data.subscription_status === 'failed') text = 'Connected, but the event subscription failed. Check the server log.';
    else if (data.connected && data.subscription_status === 'pending') text = 'Connected. Waiting for the event subscription.';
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
    if (enabled && !broker) return { error: 'Enter the broker address, or turn off Log events from MQTT.' };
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
