const NAV_SWITCHED_HERE = ['middlewares', 'live'];
const NAV_PROVIDER_GROUP = 3;
let _navFoldOpen = false;
let _navDragged = '';

function navSorted(defaults, order) {
    const out = (order || []).filter((id, i, all) => defaults.includes(id) && all.indexOf(id) === i);
    defaults.forEach((id, i) => {
        if (out.includes(id)) return;
        const before = defaults.slice(0, i).reverse().find(x => out.includes(x));
        out.splice(before === undefined ? 0 : out.indexOf(before) + 1, 0, id);
    });
    return out;
}

function navList(key) {
    const v = tmPref(key);
    return Array.isArray(v) ? v.filter(id => TAB_BY_ID[id]) : [];
}

function navGroups() {
    const order = navList('navOrder');
    return SIDE_NAV_GROUPS.map(g => ({ label: g.label, tabs: navSorted(g.tabs.filter(id => TAB_BY_ID[id]), order) }));
}

function navStartTab() {
    const start = tmPref('startTab');
    if (start && TAB_BY_ID[start] && _tabVisible(start)) return start;
    return _tabVisible('dashboard') ? 'dashboard' : 'services';
}

function navSave(key, value) {
    tmSetPref(key, value);
    buildSideNav();
    drawNavOptions();
}

function navMove(id, by) {
    const group = navGroups().find(g => g.tabs.includes(id));
    if (!group) return;
    const at = group.tabs.indexOf(id);
    if (at + by < 0 || at + by >= group.tabs.length) return;
    navPlace(id, group.tabs[at + by]);
}

function navPlace(id, target) {
    const groups = navGroups();
    const tabs = groups.find(g => g.tabs.includes(id))?.tabs;
    if (!tabs || !tabs.includes(target) || id === target) return;
    const to = tabs.indexOf(target);
    tabs.splice(tabs.indexOf(id), 1);
    tabs.splice(to, 0, id);
    navSave('navOrder', groups.flatMap(g => g.tabs));
}

function navPin(id) {
    const pinned = navList('navPinned');
    navSave('navPinned', pinned.includes(id) ? pinned.filter(x => x !== id) : [...pinned, id]);
}

function navInUse(id) {
    const apps = window._lastRenderedApps || (typeof APP_DATA !== 'undefined' ? APP_DATA : []) || [];
    const bare = name => String(name || '').split('@')[0];
    const names = id === 'middlewares' ? apps.flatMap(a => a.middlewares || []).map(bare) : apps.map(a => bare(a.service_name));
    return new Set(names.filter(Boolean)).size;
}

async function navSwitch(id) {
    if (!NAV_SWITCHED_HERE.includes(id)) {
        await toggleTabVisibility(id);
        drawNavOptions();
        return;
    }
    const hidden = navList('navHidden');
    if (hidden.includes(id)) return navSave('navHidden', hidden.filter(x => x !== id));
    const n = navInUse(id);
    if (n) {
        const answer = await _confirmWith({
            title: t('Hide this tab?'), okLabel: t('Hide tab'), danger: false,
            message: id === 'middlewares'
                ? tn('{n} middleware is used by your routes. Hiding the tab does not change or stop it.', '{n} middlewares are used by your routes. Hiding the tab does not change or stop them.', n)
                : tn('{n} service is used by your routes. Hiding the tab does not change or stop it.', '{n} services are used by your routes. Hiding the tab does not change or stop them.', n),
        });
        if (!answer.ok) return drawNavOptions();
    }
    navSave('navHidden', [...hidden, id]);
    if (_activeTab === id) switchTab('services');
}

function _navButton(icon, label, onclick) {
    const b = document.createElement('button');
    b.type = 'button';
    b.title = label;
    b.setAttribute('aria-label', label);
    b.onclick = onclick;
    const i = document.createElement('i');
    i.className = icon;
    b.append(i);
    return b;
}

function _navRow(id, group) {
    const name = TAB_BY_ID[id].label;
    const row = document.createElement('div');
    row.className = 'nav-opt';
    row.dataset.tab = id;
    const grip = document.createElement('i');
    grip.className = 'ph-bold ph-dots-six-vertical';
    const box = document.createElement('input');
    box.type = 'checkbox';
    box.checked = _tabVisible(id);
    box.disabled = id === 'services';
    box.title = box.disabled ? t('Routes always stays') : '';
    box.setAttribute('aria-label', t('Show {tab}', { tab: name }));
    box.onchange = () => navSwitch(id);
    const text = document.createElement('span');
    text.textContent = name;
    const pinned = navList('navPinned').includes(id);
    const pin = _navButton((pinned ? 'ph-fill' : 'ph-bold') + ' ph-push-pin', t('Pin {tab} to the top', { tab: name }), () => navPin(id));
    pin.setAttribute('aria-pressed', String(pinned));
    const at = group.indexOf(id);
    const up = _navButton('ph-bold ph-caret-up', t('Move {tab} up', { tab: name }), () => navMove(id, -1));
    const down = _navButton('ph-bold ph-caret-down', t('Move {tab} down', { tab: name }), () => navMove(id, 1));
    up.dataset.move = -1; up.disabled = at === 0;
    down.dataset.move = 1; down.disabled = at === group.length - 1;
    row.append(grip, box, text, pin, up, down);
    row.draggable = true;
    row.ondragstart = e => { _navDragged = id; row.classList.add('nav-opt-drag'); e.dataTransfer.effectAllowed = 'move'; };
    row.ondragend = () => { _navDragged = ''; drawNavOptions(); };
    row.ondragover = e => { if (group.includes(_navDragged)) { e.preventDefault(); row.classList.add(group.indexOf(_navDragged) < at ? 'nav-opt-after' : 'nav-opt-over'); } };
    row.ondragleave = () => row.classList.remove('nav-opt-over', 'nav-opt-after');
    row.ondrop = e => { e.preventDefault(); if (group.includes(_navDragged)) navPlace(_navDragged, id); };
    return row;
}

function keepNavFocus(box, draw) {
    const held = document.activeElement;
    const row = box.contains(held) ? held.closest('.nav-opt') : null;
    const parts = r => [...r.querySelectorAll('input, button')];
    const at = row ? parts(row).indexOf(held) : -1;
    draw();
    if (at < 0) return;
    const next = [...box.querySelectorAll('.nav-opt')].find(r => r.dataset.tab === row.dataset.tab);
    if (!next) return;
    const all = parts(next);
    (all[at] && !all[at].disabled ? all[at] : all.slice(-2).find(b => !b.disabled))?.focus();
}

function drawNavOptions() {
    const box = document.getElementById('navOptions');
    if (!box || !customizeOpen()) return;
    keepNavFocus(box, () => box.replaceChildren(...navGroups().flatMap(g => {
        const head = document.createElement('div');
        head.className = 'nav-opt-group';
        head.textContent = g.label;
        return [head, ...g.tabs.map(id => _navRow(id, g.tabs))];
    })));
    document.getElementById('navFold').checked = !!tmPref('navFoldProviders');
    const start = document.getElementById('navStart');
    const option = (value, label) => { const o = document.createElement('option'); o.value = value; o.textContent = label; return o; };
    start.replaceChildren(option('', t('Automatic')), ...navGroups().flatMap(g => g.tabs).filter(_tabVisible).map(id => option(id, TAB_BY_ID[id].label)));
    const chosen = tmPref('startTab') || '';
    start.value = [...start.options].some(o => o.value === chosen) ? chosen : '';
}
