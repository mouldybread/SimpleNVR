// Shared parts of the dialogs: the frame, form fields, help texts, and closing with Escape.
// Help is hidden behind a small button next to what it explains. Once it is not needed any more it can be
// turned off in Settings, which also removes the texts that appear when the pointer rests on a button.
const HINTS_STORAGE_KEY = 'simplenvr-hints';
let hintsOn = true;
try { hintsOn = localStorage.getItem(HINTS_STORAGE_KEY) !== 'off'; } catch (_) { /* private mode: on until turned off */ }

function hintsEnabled() { return hintsOn; }

function setHintsEnabled(on) {
    hintsOn = !!on;
    try { localStorage.setItem(HINTS_STORAGE_KEY, hintsOn ? 'on' : 'off'); } catch (_) { /* lasts until the page closes */ }
    applyHints();
}

function applyHints() {
    if (!hintsOn) { document.documentElement.setAttribute('data-hints', 'off'); return; }
    document.documentElement.removeAttribute('data-hints');
    for (const node of document.querySelectorAll('[data-title]')) {
        if (!node.getAttribute('title')) node.setAttribute('title', node.getAttribute('data-title'));
        node.removeAttribute('data-title');
    }
}

// Some titles change with the state of their button, so they are taken away when the pointer arrives.
function hideTitle(event) {
    if (hintsOn || !event.target || typeof event.target.closest !== 'function') return;
    const node = event.target.closest('[title]');
    if (!node) return;
    node.setAttribute('data-title', node.getAttribute('title'));
    node.removeAttribute('title');
}

function uiNode(tag, text = '', className = '') {
    const node = document.createElement(tag);
    node.textContent = String(text);
    if (className) node.className = className;
    return node;
}

function uiButton(id, label, className, handler) {
    const button = uiNode('button', label, className);
    button.id = id; button.type = 'button';
    button.addEventListener('click', handler);
    return button;
}

// The text opens below the nearest positioned parent (.field), so it always fits the dialog.
function hintNode(text, about, id = '') {
    const hint = uiNode('details', '', 'hint');
    const summary = uiNode('summary', '?');
    summary.setAttribute('aria-label', 'Help: ' + about);
    const body = uiNode('p', text);
    if (id) body.id = id;
    hint.appendChild(summary); hint.appendChild(body);
    return hint;
}

// For fixed template strings only. Never pass server text, labels or camera names.
function hintMarkup(text, about) {
    return `<details class="hint"><summary aria-label="Help: ${about}">?</summary><p>${text}</p></details>`;
}

// The frame of one dialog. Returns the modal, its scrolling body and its footer; a footer that stays
// empty is not shown.
function buildDialog(id, title, close) {
    const modal = uiNode('div', '', 'modal');
    modal.id = id;
    const content = uiNode('div', '', 'modal-content');
    content.setAttribute('role', 'dialog'); content.setAttribute('aria-modal', 'true'); content.setAttribute('aria-label', title);
    const button = uiNode('button', '\u00d7', 'close');
    button.type = 'button'; button.setAttribute('aria-label', 'Close');
    button.addEventListener('click', close);
    content.appendChild(button);
    content.appendChild(uiNode('h2', title));
    const body = uiNode('div', '', 'dialog-body');
    content.appendChild(body);
    modal.appendChild(content);
    modal.addEventListener('click', event => { if (event.target === modal) close(); });
    document.body.appendChild(modal);
    return {
        modal,
        body,
        footer(...nodes) {
            const footer = uiNode('div', '', 'dialog-footer');
            for (const node of nodes) footer.appendChild(node);
            content.appendChild(footer);
            return footer;
        }
    };
}

function uiField(id, label, input, options = {}) {
    const field = uiNode('div', '', 'field');
    const head = uiNode('div', '', 'field-head');
    const title = uiNode('label', label);
    title.htmlFor = id; input.id = id;
    head.appendChild(title);
    if (options.hint) head.appendChild(hintNode(options.hint, label, options.hintId));
    field.appendChild(head);
    if (options.unit) {
        const control = uiNode('div', '', 'field-control');
        control.appendChild(input); control.appendChild(uiNode('span', options.unit, 'field-note'));
        field.appendChild(control);
    } else field.appendChild(input);
    return field;
}

function uiFieldRow(...fields) {
    const row = uiNode('div', '', 'field-row');
    for (const field of fields) row.appendChild(field);
    return row;
}

function uiInput(type, props = {}) {
    const input = document.createElement('input');
    input.type = type;
    for (const key of Object.keys(props)) input[key] = props[key];
    return input;
}

function uiSwitch(id, label, hint = '') {
    const row = uiNode('div', '', 'field switch-row');
    const input = uiInput('checkbox', { className: 'switch' });
    input.id = id; input.setAttribute('role', 'switch');
    const title = uiNode('label', label);
    title.htmlFor = id;
    row.appendChild(input); row.appendChild(title);
    if (hint) row.appendChild(hintNode(hint, label));
    return row;
}

function uiStatus(id) {
    const status = uiNode('p', '', 'status-line');
    status.id = id; status.setAttribute('aria-live', 'polite');
    return status;
}

// Closes open help texts and row menus, except the one that was clicked.
function closePopovers(keep = null) {
    let closed = false;
    for (const node of document.querySelectorAll('details.hint[open], details.menu[open]')) {
        if (keep && node.contains(keep)) continue;
        node.open = false; closed = true;
    }
    return closed;
}

// Escape closes an open help text or menu first, then the dialog on top.
function closeWithEscape(event) {
    if (event.key !== 'Escape' || event.defaultPrevented) return;
    if (closePopovers()) return;
    const layer = modal => Number(modal.style.zIndex) || 1000;
    const top = [...document.querySelectorAll('.modal.active')].reduce((best, modal) => !best || layer(modal) >= layer(best) ? modal : best, null);
    const button = top && top.querySelector('.close');
    if (button) button.click();
}

if (typeof document.addEventListener === 'function') {
    document.addEventListener('mouseover', hideTitle, true);
    document.addEventListener('click', event => { closePopovers(event.target); });
    document.addEventListener('keydown', closeWithEscape);
}
if (document.documentElement) applyHints();
