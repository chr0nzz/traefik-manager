const LOOK_SWATCHES = [['Traefik', '#24a1de'], ['Indigo', '#6f7bf7'], ['Violet', '#a371f7'], ['Pink', '#e0699f'], ['Clay', '#d9805d'], ['Teal', '#1abc9c'], ['Olive', '#96a53c'], ['Slate', '#8496ad']];

function _lookNow() {
    return { mode: window.TM_DEFAULT_THEME || 'dark', themePreset: tmPref('themePreset'), accentColor: tmPref('accentColor'), contrast: tmPref('contrast'), density: tmPref('density') };
}

function customizeOpen() { return document.documentElement.classList.contains('tm-customize'); }

function toggleCustomize(open) {
    const on = open === undefined ? !customizeOpen() : open;
    const btn = document.getElementById('customizeBtn');
    const panel = document.getElementById('customizePanel');
    if (!panel || on === customizeOpen()) return;
    document.documentElement.classList.toggle('tm-customize', on);
    btn?.setAttribute('aria-expanded', on);
    if (on) {
        drawCustomize();
        panel.querySelector('button')?.focus();
    } else btn?.focus();
    if (typeof reflowNav === 'function') reflowNav();
}

function setLook(key, value) {
    const held = document.activeElement;
    const at = held?.parentElement ? [...held.parentElement.children].indexOf(held) : -1;
    const box = held?.closest('#lookPresets, #lookSwatches');
    tmSetPref(key, value);
    TMLook.apply(_lookNow());
    if (box) box.children[at]?.focus();
}

function setDensity(value) {
    tmSetPref('density', value);
    document.documentElement.classList.toggle('tm-compact', value === 'compact');
    drawCustomize();
    if (typeof reflowNav === 'function') reflowNav();
}

let _lookPreview = false;

function previewAccent(value) {
    _lookPreview = true;
    TMLook.apply({ ..._lookNow(), accentColor: value });
    _lookPreview = false;
    _drawAccentNote();
}

function _drawAccentNote() {
    const note = document.getElementById('lookAccentNote');
    if (!note) return;
    const asked = TMLook.choice.accentColor || '';
    const shown = TMLook.compute(TMLook.choice, matchMedia('(prefers-color-scheme: dark)').matches).accentShown;
    note.textContent = !asked ? t('The accent comes with the preset.')
        : shown === asked ? '' : t('{asked} would be hard to read here. Shown as {shown}.', { asked, shown });
}

function _presetButton(id, preset, dark, on) {
    const c = preset[dark ? 'dark' : 'light'];
    const part = (tag, css) => { const el = document.createElement(tag); Object.assign(el.style, css); return el; };
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'look-preset';
    button.setAttribute('aria-pressed', String(on));
    button.onclick = () => setLook('themePreset', id);
    const mini = part('span', { background: c.bg });
    mini.className = 'look-mini';
    const page = part('i', { background: c.card, borderColor: c.border });
    page.append(part('u', { background: c.accent }), part('u', { background: c.muted }));
    mini.append(part('i', { background: c.card, borderColor: c.border }), page);
    const name = document.createElement('span');
    name.translate = false;
    name.textContent = preset.name;
    button.append(mini, name);
    return button;
}

function drawCustomize() {
    if (!customizeOpen() || _lookPreview) return;
    const look = _lookNow();
    const dark = document.documentElement.getAttribute('data-theme') === 'dark';
    document.querySelectorAll('#customizePanel [data-look]').forEach(b => {
        b.setAttribute('aria-pressed', String(look[b.dataset.look] === b.dataset.value));
    });
    const presets = document.getElementById('lookPresets');
    presets.replaceChildren(...Object.entries(TMLook.PRESETS).map(([id, preset]) => _presetButton(id, preset, dark, id === look.themePreset)));
    const own = document.createElement('input');
    own.type = 'color';
    own.value = look.accentColor || TMLook.compute(look, matchMedia('(prefers-color-scheme: dark)').matches).look.accent;
    own.title = t('Own colour');
    own.setAttribute('aria-label', own.title);
    own.oninput = () => previewAccent(own.value);
    own.onchange = () => setLook('accentColor', own.value);
    document.getElementById('lookSwatches').replaceChildren(...LOOK_SWATCHES.map(([name, colour]) => {
        const b = document.createElement('button');
        b.type = 'button';
        b.style.background = colour;
        b.title = name;
        b.setAttribute('aria-label', name);
        b.setAttribute('aria-pressed', String(look.accentColor === colour));
        b.onclick = () => setLook('accentColor', colour);
        return b;
    }), own);
    document.getElementById('lookAccentReset').style.display = look.accentColor ? '' : 'none';
    _drawAccentNote();
    drawNavOptions();
}
