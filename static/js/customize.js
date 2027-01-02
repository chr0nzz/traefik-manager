const LOOK_SWATCHES = [
    [tc('colour', 'Blue'), '#24a1de'], [tc('colour', 'Indigo'), '#6f7bf7'], [tc('colour', 'Violet'), '#a371f7'], [tc('colour', 'Pink'), '#e0699f'],
    [tc('colour', 'Orange'), '#d9805d'], [tc('colour', 'Teal'), '#1abc9c'], [tc('colour', 'Olive'), '#96a53c'], [tc('colour', 'Slate'), '#8496ad'],
];

function _lookNow() {
    const preset = tmPref('themePreset');
    return { mode: window.TM_DEFAULT_THEME || 'dark', themePreset: Object.hasOwn(TMLook.PRESETS, preset) ? preset : TMLook.DEFAULT, accentColor: tmPref('accentColor'), contrast: tmPref('contrast'), density: tmPref('density') };
}

function customizeOpen() { return document.documentElement.classList.contains('tm-customize'); }

function toggleCustomize(open) {
    const on = open === undefined ? !customizeOpen() : open;
    const btn = document.getElementById('customizeBtn');
    const panel = document.getElementById('customizePanel');
    if (!panel || on === customizeOpen()) return;
    if (on) document.querySelectorAll('.detail-panel.open').forEach(p => {
        if (p.id === 'rmGroupsModal' || p.id === 'pqPanel' || !(p.matches('.detail-panel-form') || p.querySelector('.detail-panel-form'))) window[MODAL_CLOSERS[p.id]]?.();
    });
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
    const compact = value === 'compact';
    tmSetPref('density', value);
    tmSetPref('compactStatCards', compact);
    document.documentElement.classList.toggle('tm-compact', compact);
    applyUiPrefs();
    loadUiTogglesIntoModal();
    drawCustomize();
    if (typeof reflowNav === 'function') reflowNav();
}

const CUSTOMIZE_KEYS = [
    'themePreset', 'accentColor', 'contrast', 'density', 'compactStatCards',
    'navOrder', 'navPinned', 'navHidden', 'navFoldProviders', 'startTab',
    'dashPodDensity', 'dashColumns', 'dashFields',
];

async function resetCustomize() {
    const answer = await _confirmWith({
        title: t('Reset to defaults'), okLabel: tc('button', 'Reset'),
        message: t('Colours, spacing, tabs and dashboard options go back to the defaults in every browser, the order of the sections only on this server. Optional tabs, groups and hidden apps stay as they are.'),
    });
    if (!answer.ok) return;
    CUSTOMIZE_KEYS.forEach(key => {
        const value = TM_PREF_DEFAULTS[key];
        tmSetPref(key, Array.isArray(value) ? [...value] : value);
    });
    setTheme('dark');
    TMLook.apply(_lookNow());
    setDensity(TM_PREF_DEFAULTS.density);
    buildSideNav();
    await window.dashResetOrder();
    setDashPodDensity(TM_PREF_DEFAULTS.dashPodDensity);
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
    const shown = _accentFor(asked);
    const own = asked && !LOOK_SWATCHES.some(([, colour]) => colour === asked);
    note.textContent = own && shown !== asked ? t('{asked} would be hard to read here. Shown as {shown}.', { asked, shown }) : '';
    const dot = document.querySelector('#lookSwatches .look-swatch:last-child .look-dot');
    if (own && dot) { dot.classList.remove('look-dot-any'); dot.style.background = shown; }
}

function _accentFor(colour) {
    return TMLook.compute({ ..._lookNow(), accentColor: colour }, matchMedia('(prefers-color-scheme: dark)').matches).accentShown;
}

function _swatch(tag, name, colour, on) {
    const el = document.createElement(tag);
    el.className = 'look-swatch' + (on ? ' on' : '');
    const dot = document.createElement('span');
    dot.className = 'look-dot' + (colour ? '' : ' look-dot-any');
    if (colour) {
        dot.style.background = colour;
        dot.style.color = TMLook.ratio(colour, '#ffffff') >= TMLook.ratio(colour, '#000000') ? '#ffffff' : '#000000';
    }
    if (on) {
        const mark = document.createElement('i');
        mark.className = 'ph-bold ph-check';
        dot.append(mark);
    }
    const text = document.createElement('span');
    text.className = 'look-name';
    text.textContent = name;
    el.append(dot, text);
    return el;
}

function _drawSwatches(look) {
    const chosen = look.accentColor;
    const button = (name, value) => {
        const b = _swatch('button', name, _accentFor(value), chosen === value);
        b.type = 'button';
        b.title = name;
        b.setAttribute('aria-pressed', String(chosen === value));
        b.onclick = () => setLook('accentColor', value);
        return b;
    };
    const isOwn = !!chosen && !LOOK_SWATCHES.some(([, colour]) => colour === chosen);
    const own = _swatch('label', tc('colour', 'Custom'), isOwn ? _accentFor(chosen) : '', isOwn);
    const input = document.createElement('input');
    input.type = 'color';
    input.value = chosen || _accentFor('');
    input.title = t('Own colour');
    input.setAttribute('aria-label', input.title);
    input.oninput = () => previewAccent(input.value);
    input.onchange = () => setLook('accentColor', input.value);
    own.append(input);
    document.getElementById('lookSwatches').replaceChildren(button(tc('colour', 'Preset'), ''), ...LOOK_SWATCHES.map(([name, colour]) => button(name, colour)), own);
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
    name.translate = id === TMLook.DEFAULT;
    name.textContent = id === TMLook.DEFAULT ? tc('preset', 'Default') : preset.name;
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
    _drawSwatches(look);
    _drawAccentNote();
    drawNavOptions();
}
