// Settings: help texts for this browser, and the sign-in timeouts. Saving the timeouts restarts SimpleNVR so they take effect.
const SESSION_SETTINGS_URL = '/api/settings/session';
const SESSION_RESTART_URL = '/api/settings/restart';
const PROJECT_URL = 'https://github.com/mouldybread/SimpleNVR';
const SESSION_SAVE_LABEL = 'Save and restart';
let sessionSettingsArmed = false;
let sessionSettingsArmTimer = null;

function sessionSettingsStatus(text) {
    const status = document.getElementById('session-settings-status');
    if (status) status.textContent = text;
}

function disarmSessionSettings() {
    if (sessionSettingsArmTimer !== null) clearTimeout(sessionSettingsArmTimer);
    sessionSettingsArmTimer = null;
    sessionSettingsArmed = false;
    const button = document.getElementById('session-settings-save');
    if (button) button.textContent = SESSION_SAVE_LABEL;
}

function createSessionSettingsModal() {
    const { modal, body, footer } = buildDialog('session-settings-modal', 'Settings', closeSessionSettings);
    const browser = uiNode('div', '', 'dialog-section');
    browser.appendChild(uiNode('h3', 'This browser'));
    const hints = uiSwitch('settings-show-hints', 'Show help');
    hints.appendChild(uiNode('span', 'The ? buttons and the names of the icons', 'field-note'));
    hints.children[0].addEventListener('change', event => setHintsEnabled(event.target.checked));
    browser.appendChild(hints);
    body.appendChild(browser);

    const session = uiNode('div', '', 'dialog-section');
    session.appendChild(uiNode('h3', 'Sign-in'));
    session.appendChild(uiFieldRow(
        uiField('session-idle-minutes', 'Sign out when idle for', uiInput('number', { min: '1', max: '1440', step: '1' }), { unit: 'minutes', hint: '1 to 1440 minutes (24 hours).' }),
        uiField('session-lifetime-minutes', 'Sign out at the latest after', uiInput('number', { min: '5', max: '43200', step: '1' }), { unit: 'minutes', hint: '5 to 43200 minutes (30 days), even when SimpleNVR is in use.' })));
    session.appendChild(uiNode('p', 'Saving restarts SimpleNVR: recording pauses until it is back, exports stop and everyone is signed out.', 'dialog-text'));
    session.appendChild(uiStatus('session-settings-status'));
    body.appendChild(session);
    const about = uiNode('a', 'SimpleNVR', 'field-note push');
    about.id = 'settings-version'; about.href = PROJECT_URL; about.target = '_blank'; about.rel = 'noopener noreferrer';
    footer(about, uiButton('session-settings-save', SESSION_SAVE_LABEL, 'btn btn-primary', saveSessionSettings));
    return modal;
}

function applySessionSettings(data) {
    const keys = ['idle_minutes', 'lifetime_minutes', 'active_idle_minutes', 'active_lifetime_minutes'];
    if (!data || keys.some(key => !Number.isInteger(data[key]))) throw new Error('Unexpected response from the server');
    if (data.version) document.getElementById('settings-version').textContent = data.version === 'dev' ? 'SimpleNVR development build' : 'SimpleNVR ' + data.version;
    document.getElementById('session-idle-minutes').value = String(data.idle_minutes);
    document.getElementById('session-lifetime-minutes').value = String(data.lifetime_minutes);
    sessionSettingsStatus(data.restart_required
        ? `Running now: idle ${data.active_idle_minutes} min, maximum ${data.active_lifetime_minutes} min. The saved values apply after a restart.`
        : '');
}

async function fetchSessionSettings() {
    sessionSettingsStatus('Loading...');
    try {
        const response = await fetch(SESSION_SETTINGS_URL, { credentials: 'same-origin', cache: 'no-store' });
        if (!response.ok) throw new Error('HTTP ' + response.status);
        applySessionSettings(await response.json());
    } catch (error) {
        sessionSettingsStatus('Unable to load the sign-in settings: ' + error.message);
    }
}

async function sessionSettingsPost(url, body) {
    const response = await fetch(url, {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body)
    });
    const text = await response.text();
    if (!response.ok) throw new Error(text.trim() || 'HTTP ' + response.status);
    return text;
}

async function saveSessionSettings() {
    const idle = Number(document.getElementById('session-idle-minutes').value);
    const lifetime = Number(document.getElementById('session-lifetime-minutes').value);
    if (!Number.isInteger(idle) || !Number.isInteger(lifetime)) {
        sessionSettingsStatus('Enter whole numbers of minutes.');
        return;
    }
    const button = document.getElementById('session-settings-save');
    if (!sessionSettingsArmed) {
        sessionSettingsArmed = true;
        button.textContent = 'Click Again to Confirm';
        sessionSettingsStatus('This restarts SimpleNVR now. Click again within 3 seconds to continue.');
        sessionSettingsArmTimer = setTimeout(disarmSessionSettings, 3000);
        return;
    }
    disarmSessionSettings();
    button.disabled = true;
    let saved = false;
    try {
        const data = JSON.parse(await sessionSettingsPost(SESSION_SETTINGS_URL, { idle_minutes: idle, lifetime_minutes: lifetime }));
        applySessionSettings(data);
        saved = true;
        if (!data.restart_required) {
            sessionSettingsStatus('No change from the running settings, so no restart is needed.');
            button.disabled = false;
            return;
        }
        await sessionSettingsPost(SESSION_RESTART_URL, {});
        sessionSettingsStatus('Restarting... you will be returned to the sign-in page. If SimpleNVR does not come back, its container has no automatic restart policy; start it again manually.');
        if (typeof showInfo === 'function') showInfo('SimpleNVR is restarting to apply the new sign-in settings.');
    } catch (error) {
        const message = (saved ? 'Saved, but the restart failed: ' : 'Not saved: ') + error.message;
        sessionSettingsStatus(message);
        if (typeof showError === 'function') showError(message);
        button.disabled = false;
    }
}

function openSessionSettings() {
    const modal = document.getElementById('session-settings-modal') || createSessionSettingsModal();
    modal.classList.add('active'); modal.style.display = 'block';
    document.getElementById('settings-show-hints').checked = hintsEnabled();
    fetchSessionSettings();
}

function closeSessionSettings() {
    disarmSessionSettings();
    const modal = document.getElementById('session-settings-modal');
    if (!modal) return;
    modal.classList.remove('active'); modal.style.display = 'none';
}

// Exports belong to the session, so signing out loses the ones that are still being made. The first click says so.
let signOutWarnedAt = 0;
function signOut() {
    if (typeof exportUiBusy === 'function' && exportUiBusy() && Date.now() - signOutWarnedAt > 10000) {
        signOutWarnedAt = Date.now();
        showHint('Signing out loses the exports that are still running. Click Sign out again to continue.');
        return;
    }
    document.getElementById('logout-form').submit();
}
