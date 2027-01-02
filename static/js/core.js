function showToast(msg, type='success', record=true, category='') {
    const icon = type === 'success' ? 'ph-check-circle' : 'ph-warning-circle';
    const color = type === 'success' ? 'text-green-400' : 'text-red-400';
    const el = document.createElement('div');
    el.className = `toast-item ${type}`;
    el.innerHTML = `<i class="ph-fill ${icon} ${color} text-lg"></i><span>${_esc(msg)}</span>`;
    document.getElementById('toastContainer').appendChild(el);
    setTimeout(() => { el.style.animation='slideOut 0.3s ease forwards'; setTimeout(()=>el.remove(),300); }, _toastTime(msg));
    if (record) _recordNotification(msg, type, category);
}

function _toastTime(msg) {
    return Math.min(15000, Math.max(4000, String(msg || '').length * 60));
}

const _TOAST_CATEGORY_BY_PANEL = {
    agents: 'agent', backups: 'backup', auth: 'security',
};
const _TOAST_CATEGORY_BY_TAB = {
    certs: 'certs', crowdsec: 'crowdsec', logs: 'traefik',
};

function _toastCategory() {
    try {
        for (const el of document.querySelectorAll('[id^="mpanel-"]')) {
            if (el.offsetParent === null) continue;
            const hit = _TOAST_CATEGORY_BY_PANEL[el.id.slice('mpanel-'.length)];
            if (hit) return hit;
        }
        if (typeof _activeTab === 'string') {
            const hit = _TOAST_CATEGORY_BY_TAB[_activeTab];
            if (hit) return hit;
        }
    } catch (e) {}
    return 'config';
}

async function _recordNotification(msg, type, category) {
    if (!category) category = _toastCategory();
    if (typeof _csrfHeaders !== 'function') return;
    try {
        const res = await fetch('/api/notifications/log', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', 'X-Requested-With': 'fetch', ..._csrfHeaders() },
            body: JSON.stringify({ message: msg, category,
                type: type === 'success' ? 'success' : type === 'info' ? 'info' : 'error' }),
        });
        const json = await res.json();
        if (json && json.stored) fetchNotifications();
    } catch (e) {}
}

const OPTIONAL_TABS = ['dashboard', 'routemap', 'docker', 'kubernetes', 'swarm', 'nomad', 'ecs', 'consulcatalog', 'redis', 'etcd', 'consul', 'zookeeper', 'http_provider', 'file_external', 'internal', 'certs', 'tls', 'crowdsec', 'plugins', 'logs', 'static'];

let _visibleTabsCache = {};
let _localTabsCache   = {};

const TAB_DEFS = [
    { id: 'dashboard',     label: tc('label', 'Dashboard'),       icon: 'ph-house' },
    { id: 'services',      label: tc('label', 'Routes'),          icon: 'ph-arrows-split' },
    { id: 'middlewares',   label: tc('label', 'Middlewares'),     icon: 'ph-stack' },
    { id: 'live',          label: tc('label', 'Services'),        icon: 'ph-hard-drives' },
    { id: 'routemap',      label: t('Route Map'),       icon: 'ph-tree-structure' },
    { id: 'logs',          label: tc('label', 'Logs'),            icon: 'ph-receipt' },
    { id: 'crowdsec',      label: 'CrowdSec',        icon: 'ph-shield' },
    { id: 'certs',         label: tc('label', 'Certs'),           icon: 'ph-shield-check' },
    { id: 'tls',           label: t('TLS Options'),     icon: 'ph-lock-laminated' },
    { id: 'plugins',       label: tc('label', 'Plugins'),         icon: 'ph-puzzle-piece' },
    { id: 'static',        label: t('Static Config'),   icon: 'ph-file-code' },
    { id: 'docker',        label: 'Docker',          icon: 'ph-cube' },
    { id: 'kubernetes',    label: 'Kubernetes',      icon: 'ph-circles-three' },
    { id: 'swarm',         label: 'Swarm',           icon: 'ph-graph' },
    { id: 'nomad',         label: 'Nomad',           icon: 'ph-circles-four' },
    { id: 'ecs',           label: 'ECS',             icon: 'ph-cloud' },
    { id: 'consulcatalog', label: 'Consul Catalog',  icon: 'ph-address-book' },
    { id: 'redis',         label: 'Redis',           icon: 'ph-database' },
    { id: 'etcd',          label: 'etcd',            icon: 'ph-database' },
    { id: 'consul',        label: 'Consul KV',       icon: 'ph-database' },
    { id: 'zookeeper',     label: 'ZooKeeper',       icon: 'ph-database' },
    { id: 'internal',      label: tc('label', 'Internal'),        icon: 'ph-traffic-signal' },
    { id: 'http_provider', label: t('HTTP Provider'),   icon: 'ph-link' },
    { id: 'file_external', label: t('File (external)'), icon: 'ph-file-text' },
];
const TAB_BY_ID = Object.fromEntries(TAB_DEFS.map(t => [t.id, t]));

const _tabCounts = {};

function setTabCount(tab, n) {
    const val = (n === null || n === undefined || n === '' || n === '-') ? null : String(n);
    if (_tabCounts[tab] === val) return;
    _tabCounts[tab] = val;
    const el = document.querySelector('#sbtn-' + tab + ' .side-nav-count');
    if (el) { el.textContent = val === null ? '' : tmDigits(val); el.style.display = val === null ? 'none' : ''; }
    else buildSideNav();
}

const SIDE_NAV_GROUPS = [
    { label: tc('label', 'Traffic'),        tabs: ['dashboard', 'services', 'middlewares', 'live', 'routemap'] },
    { label: tc('label', 'Observability'),  tabs: ['logs', 'crowdsec'] },
    { label: tc('label', 'Infrastructure'), tabs: ['certs', 'tls', 'plugins', 'static'] },
    { label: tc('label', 'Providers'),      tabs: ['docker', 'kubernetes', 'swarm', 'nomad', 'ecs', 'consulcatalog', 'redis', 'etcd', 'consul', 'zookeeper', 'http_provider', 'file_external', 'internal'] },
];

function _tabVisible(tab) {
    if (OPTIONAL_TABS.includes(tab)) return !!_visibleTabsCache[tab];
    return !(NAV_SWITCHED_HERE.includes(tab) && navList('navHidden').includes(tab));
}

let _activeTab = 'services';

function buildSideNav() {
    const nav = document.getElementById('sideNavItems');
    if (!nav) return;
    nav.innerHTML = '';
    const collapsed = window.innerWidth >= 768
        && document.documentElement.classList.contains('tm-nav-collapsed');

    const make = (def) => {
        const item = document.createElement('button');
        item.className = 'side-nav-item' + (def.id === _activeTab ? ' active' : '');
        item.id = 'sbtn-' + def.id;
        item.title = collapsed ? def.label : '';
        item.onclick = () => { closeSideNavDrawer(); switchTab(def.id); };
        const count = _tabCounts[def.id];
        item.innerHTML = `<i class="ph-bold ${_esc(def.icon)}"></i>`
            + `<span class="side-nav-label">${_esc(def.label)}</span>`
            + `<span class="side-nav-count"${count === null || count === undefined ? ' style="display:none"' : ''}>`
            + `${count === null || count === undefined ? '' : _esc(tmDigits(count))}</span>`;
        return item;
    };

    const head = (text) => {
        const el = document.createElement('div');
        el.className = 'side-nav-section';
        el.textContent = text;
        nav.appendChild(el);
    };
    const groups = navGroups();
    const grouped = new Set(groups.flatMap(g => g.tabs));
    const pinned = navList('navPinned').filter(_tabVisible);
    const shown = id => _tabVisible(id) && !pinned.includes(id);
    if (pinned.length) {
        head(tc('label', 'Pinned'));
        pinned.forEach(id => nav.appendChild(make(TAB_BY_ID[id])));
    }
    TAB_DEFS.filter(d => !grouped.has(d.id) && shown(d.id)).forEach(d => nav.appendChild(make(d)));

    groups.forEach((group, at) => {
        const present = group.tabs.filter(shown);
        if (!present.length) return;
        if (at === NAV_PROVIDER_GROUP && tmPref('navFoldProviders') && !collapsed) {
            const open = _navFoldOpen || present.includes(_activeTab);
            const fold = make({ id: 'providers-fold', label: group.label, icon: 'ph-plugs-connected' });
            fold.setAttribute('aria-expanded', String(open));
            fold.onclick = () => { _navFoldOpen = !open; buildSideNav(); document.getElementById('sbtn-providers-fold')?.focus(); };
            const caret = document.createElement('i');
            caret.className = 'ph-bold ' + (open ? 'ph-caret-down' : 'ph-caret-right') + ' side-nav-caret';
            fold.appendChild(caret);
            nav.appendChild(fold);
            if (open) present.forEach(id => { const item = make(TAB_BY_ID[id]); item.classList.add('side-nav-in'); nav.appendChild(item); });
            return;
        }
        head(group.label);
        present.forEach(id => nav.appendChild(make(TAB_BY_ID[id])));
    });
}

function _tmMono(name) {
    const m = String(name || '').replace(/[^A-Za-z0-9]/g, '');
    return (m.slice(0, 2) || '?').toUpperCase();
}

function revealBelowFold(el) {
    if (!el) return;
    const r = el.getBoundingClientRect();
    if (r.height === 0 && r.top === 0) return;
    if (r.top >= 0 && r.top < window.innerHeight * 0.6) return;
    el.scrollIntoView({ behavior: 'smooth', block: 'start' });
}

const MODAL_CLOSERS = {
    appModal:        'closeModal',
    mwModal:         'closeMwModal',
    detailPanel:     'closeRouteDetail',
    settingsModal:   'closeSettingsModal',
    tlsOptionsModal: 'closeTlsOptionModal',
    pqPanel:         'pqAside',
    ipDiagModal:     'closeIpDiagModal',
    csBanModal:      'closeCsBanModal',
    trustedIpsModal: 'closeTrustedIpsModal',
    rmEditModal:     'rmCloseEditModal',
    rmGroupsModal:   'rmCloseGroupsModal',
    mwDetailPanel:     'closeMwDetail',
    svcDetailPanel:    'closeSvcDetail',
    rmNodeDetailPanel: 'closeRmNodeDetail',
    pluginDetailPanel: 'closePluginDetail',
    logDetailPanel:    'closeLogDetail',
    tlsOptDetailPanel: 'closeTlsOptDetail',
    mwTplPanel:        'closeTemplatesPanel',
    serviceModal:      'closeServiceModal',
    pluginForm:        'closePluginForm',
};

function closeOtherPanels(keepId) {
    const open = new Set(
        [...document.querySelectorAll('.detail-panel.open, .modal-overlay.open')].map(el => el.id));
    document.querySelectorAll('.modal-overlay, .detail-panel').forEach(el => {
        if (el.id && el.style.display && el.style.display !== 'none') open.add(el.id);
    });
    open.forEach(id => {
        if (!id || id === keepId) return;
        const fn = window[MODAL_CLOSERS[id]];
        if (typeof fn === 'function') fn();
        else document.getElementById(id)?.classList.remove('open');
    });
}

function _detailDockActive() {
    return !document.documentElement.classList.contains('tm-fixed')
        && !document.documentElement.classList.contains('tm-settings-open')
        && window.matchMedia('(min-width: 1440px)').matches;
}

function _isRtl() {
    return document.documentElement.dir === 'rtl';
}

function _panelLeftUnder(r, panelW) {
    if (_isRtl()) return Math.max(8, Math.min(r.left, window.innerWidth - panelW - 8));
    return Math.max(8, r.right - panelW);
}

function _initDetailPanelSizers() {
    document.querySelectorAll('.detail-panel').forEach(panel => {
        if (panel.querySelector('.detail-panel-sizer')) return;
        const grip = document.createElement('div');
        grip.className = 'detail-panel-sizer';
        grip.title = t('Drag to resize - double-click to reset');
        panel.appendChild(grip);
        let dragging = false;
        const reset = () => { panel.style.width = ''; panel.style.maxWidth = ''; };
        grip.addEventListener('pointerdown', e => {
            dragging = true;
            grip.classList.add('dragging');
            grip.setPointerCapture(e.pointerId);
            document.body.style.userSelect = 'none';
            e.preventDefault();
        });
        grip.addEventListener('pointermove', e => {
            if (!dragging) return;
            const fromEdge = _isRtl() ? e.clientX : window.innerWidth - e.clientX;
            const w = Math.min(Math.max(Math.round(fromEdge), 380), Math.round(window.innerWidth * 0.96));
            panel.style.width = w + 'px';
            panel.style.maxWidth = w + 'px';
        });
        const end = () => {
            if (!dragging) return;
            dragging = false;
            grip.classList.remove('dragging');
            document.body.style.userSelect = '';
        };
        grip.addEventListener('pointerup', end);
        grip.addEventListener('pointercancel', end);
        grip.addEventListener('dblclick', reset);
        new MutationObserver(() => {
            if (!panel.classList.contains('open')) reset();
        }).observe(panel, { attributes: true, attributeFilter: ['class'] });
    });
}

let _detailDockWanted = false;

function syncDetailDock() {
    const active = _detailDockActive();
    document.documentElement.classList.toggle('tm-detail-open', _detailDockWanted && active);
    const panel = document.getElementById('pqPanel');
    if (active) panel?.removeAttribute('aria-modal');
    else panel?.setAttribute('aria-modal', 'true');
    return active;
}

function setDetailDockOpen(on) {
    if (on && customizeOpen()) toggleCustomize(false);
    _detailDockWanted = on;
    return syncDetailDock();
}

window.matchMedia?.('(min-width: 1440px)').addEventListener?.('change', syncDetailDock);

let _sideNavSyncTimer = null;
function watchTabBarForSideNav() {
    const bar = document.getElementById('tabBar');
    if (!bar || bar._sideNavWatched) return;
    bar._sideNavWatched = true;
    new MutationObserver(() => {
        clearTimeout(_sideNavSyncTimer);
        _sideNavSyncTimer = setTimeout(buildSideNav, 80);
    }).observe(bar, { subtree: true, childList: true, characterData: true });
}

function toggleSideNavCollapse() {
    const on = document.documentElement.classList.toggle('tm-nav-collapsed');
    localStorage.setItem('tm-nav-collapsed', on ? '1' : '0');
    buildSideNav();
}

function applyTabVisibility(map) {
    if (map) _visibleTabsCache = map;
    if (!_tabVisible(_activeTab)) switchTab('services');
    buildSideNav();
    drawNavOptions();
    applyGeoipRelevance();
}

function applyGeoipRelevance() {
    const sec = document.getElementById('geoipSection');
    if (!sec) return;
    const used = !!(_visibleTabsCache.logs || _visibleTabsCache.crowdsec);
    const on   = document.getElementById('toggle-geoip')?.classList.contains('on');
    sec.style.display = (used || on) ? '' : 'none';
}

let _statsHomeMarker = null;
const STAT_TABS = ['dashboard', 'services', 'middlewares', 'live'];

function _statTabSet() {
    const raw = typeof tmPref === 'function' ? tmPref('statBarScope') : 'all';
    if (raw === 'all' || raw === undefined || raw === null || raw === '') return new Set(STAT_TABS);
    if (raw === 'none') return new Set();
    if (raw === 'dashboard') return new Set(['dashboard']);
    return new Set(String(raw).split(',').map(s => s.trim()).filter(t => STAT_TABS.includes(t)));
}

function placeStatCards() {
    const ov = document.getElementById('overviewSection');
    if (!ov) return;
    if (!_statsHomeMarker) {
        _statsHomeMarker = document.createElement('div');
        _statsHomeMarker.style.display = 'none';
        ov.parentElement.insertBefore(_statsHomeMarker, ov);
    }
    const active = document.querySelector('main .tab-content.active');
    const tab = active ? active.id.replace(/^tab-/, '') : '';
    if (!_statTabSet().has(tab)) { _statsHomeMarker.insertAdjacentElement('afterend', ov); return; }
    const bar = active.querySelector('.filter-bar');
    if (bar) bar.insertAdjacentElement('afterend', ov);
    else active.insertAdjacentElement('afterbegin', ov);
}

function _serverNow() {
    return typeof _activeAgent !== 'undefined' && _activeAgent ? String(_activeAgent.id) : '';
}

const _agentLink = {}, _agentLinkAsked = {};

function _agentLinkSeen(input, res) {
    const path = typeof input === 'string' ? _tmAppPath(input) : '', health = path.match(/^\/api\/agents\/([^/?]+)\/health$/);
    const proxied = path.match(/^\/api\/agents\/proxy\/([^/?]+)\//), checked = path.match(/^\/api\/routes\/health\?agent_id=([^&]+)/);
    const named = health || proxied || checked, server = named ? decodeURIComponent(named[1]) : _serverNow();
    if (!server) return;
    if (proxied && res.ok) { if (_agentLink[server]) _agentLinkAsk(server); return; }
    if (res.status !== 502 && !health && !(checked && res.ok)) return;
    res.clone().json().then(d => {
        if (!d) return;
        if (health) _agentHealthSeen(server, d);
        if (checked && res.ok) { if ((d.link === 'refused') !== !!_agentLink[server]) _agentLinkAsk(server); }
        else if (d.reason === 'not_post_quantum') _agentLinkSet(server, true);
        else if (health && d.ok) _agentLinkSet(server, false);
    }).catch(() => {});
}

function _serverRefused() { return !!_agentLink[_serverNow()]; }

function _agentLinkAsk(server) {
    if (Date.now() - (_agentLinkAsked[server] || 0) < 10000) return;
    _agentLinkAsked[server] = Date.now();
    fetch('/api/agents/' + encodeURIComponent(server) + '/health').catch(() => {});
}

function _agentHealthSeen(server, d) {
    if (typeof _agentHealthInfo === 'undefined') return;
    _agentHealthInfo[server] = d;
    _agentHealthCache[server] = d.ok ? 'var(--green)' : 'var(--red)';
    const dot = document.getElementById('ss-dot-' + server);
    if (dot) dot.style.background = _agentHealthCache[server];
    _renderDrawerServerList();
}

if (typeof _agentSubLine === 'function') {
    const line = _agentSubLine, warn = _warnIfAgentUnreachable, refused = a => _agentHealthInfo[a.id]?.reason === 'not_post_quantum';
    window._agentSubLine = a => (refused(a) ? tc('label', 'Refused') : line(a));
    window._warnIfAgentUnreachable = a => { if (!refused(a)) warn(a); };
}

function _agentLinkSet(server, refused) {
    const was = !!_agentLink[server];
    _agentLink[server] = refused;
    if (server !== _serverNow()) return;
    agentLinkBar(refused ? server : '');
    if (was && !refused) _agentLinkBack();
}

function _agentLinkBack() {
    if (!_staticPendingChanges) _staticLoadedFor = null;
    refreshStaticTabAvailability();
    if (!['services', 'middlewares'].includes(_activeTab)) refreshRoutes();
    switchTab(_activeTab);
    loadOverviewStats();
}

function agentLinkBar(server) {
    const old = document.getElementById('agentLinkBar');
    document.documentElement.classList.toggle('tm-agent-refused', !!server);
    if (!server) { old?.remove(); return; }
    if (old?.dataset.server === server) return;
    old?.remove();
    document.querySelector('main')?.insertAdjacentHTML('afterbegin', `<div class="pqw-note pqw-bad agent-link-bar" id="agentLinkBar" role="alert"><span>${th('The address of this agent no longer offers post-quantum encryption, so Traefik Manager does not send its key')}.</span> <button type="button" class="btn-secondary text-xs">${th('Also accept older encryption')}</button></div>`);
    const bar = document.getElementById('agentLinkBar');
    bar.dataset.server = server;
    bar.querySelector('button').onclick = async () => { if (await setAgentLink(server, 'allow')) { _agentLinkSet(server, false); fetch('/api/agents/' + encodeURIComponent(server) + '/health').catch(() => {}); } };
}

async function setAgentLink(id, link) {
    if (link === 'allow' && !await _confirmWith({ title: t('Also accept older encryption?'), message: t('The key of this agent is then sent over encryption that can be recorded now and broken later.'), okLabel: t('Also accept older encryption'), danger: true }).then(r => r.ok)) return false;
    try {
        const res = await fetch('/api/agents/' + encodeURIComponent(id), { method: 'PUT', headers: { 'Content-Type': 'application/json', ..._csrfHeaders() }, body: JSON.stringify({ pq_link: link }) });
        if (!res.ok) { showToast(await _errText(res, t('The change could not be saved')), 'error'); return false; }
        const known = typeof _agentRegistry !== 'undefined' && _agentRegistry[id];
        if (known) known.pq_link = link;
        showToast(link === 'require' ? t('Its key is only sent over post-quantum encryption now') : t('This agent also accepts older encryption now'), 'success');
        return true;
    } catch (e) { showToast(_netErrText(e, t('The change could not be saved')), 'error'); return false; }
}

function _serverOffline() {
    const id = _serverNow(), health = id && typeof _agentHealthInfo !== 'undefined' ? _agentHealthInfo[id] : null;
    return !!health && health.ok === false;
}

function _sameServer(server) {
    if (String(server) === _serverNow()) return true;
    showToast(t('The server changed, reload the list and select again'), 'error');
    return false;
}

const _openedOn = {};

function _openedHere(what) {
    _openedOn[what] = _serverNow();
}

function _stillHere(what) {
    return _sameServer(_openedOn[what] === undefined ? _serverNow() : _openedOn[what]);
}

function _leaveServer() {
    _bulkSelected.clear();
    updateBulkBar();
    ['customConfirm', 'tmConfirm'].forEach(ask => {
        if (document.getElementById(ask + 'Overlay')?.style.display === 'flex') document.getElementById(ask + 'Cancel')?.onclick?.();
    });
    const agentsOpen = document.getElementById('mpanel-agents')?.classList.contains('active');
    closeOtherPanels(agentsOpen ? 'settingsModal' : '');
    _closeRouteMenu();
    _currentDetailApp = null;
    ['sm-backups-list', 'sm-static-backups-list', 'sm-cert-backups-list', 'gitCommitsList', 'activeAgentKeysList'].forEach(id => {
        const list = document.getElementById(id);
        if (list) list.innerHTML = '';
    });
    try { _forgetStatic(); } catch (e) {}
}

function _protoOf(item) {
    return String(item.protocol || item._proto || item.type || 'http').toLowerCase();
}

function routeKey(route) {
    return [_serverNow(), _protoOf(route), route.enabled === false ? 'off' : 'on', route.configFile || '', route.id === undefined ? route.name : route.id, route.twin || '']
        .map(v => encodeURIComponent(String(v))).join(',');
}

function tagRoutes(routes) {
    const seen = new Map();
    (routes || []).forEach(route => {
        delete route.twin;
        const key = routeKey(route), n = seen.get(key) || 0;
        seen.set(key, n + 1);
        if (n) route.twin = n + 1;
    });
    return routes;
}

function routePool() {
    return window._lastRenderedApps || (typeof APP_DATA !== 'undefined' ? APP_DATA : []) || [];
}

function findItems(ref, pool) {
    const wanted = String(ref.name === undefined ? '' : ref.name);
    const [bare, provider] = [wanted.split('@')[0], wanted.split('@')[1] || ref.provider || ''];
    return (pool || []).filter(x => {
        const name = String(x.name || '');
        if (ref.id !== undefined && String(x.id) !== String(ref.id)) return false;
        if (ref.name !== undefined && name !== wanted && (name.split('@')[0] !== bare
            || provider && (name.split('@')[1] || x.provider || 'file') !== provider)) return false;
        if (ref.protocol && _protoOf(x) !== String(ref.protocol).toLowerCase()) return false;
        if (ref.configFile && (x.configFile || '') !== ref.configFile) return false;
        return ref.enabled === undefined || (x.enabled !== false) === ref.enabled;
    });
}

function findRoutes(ref, pool = routePool()) {
    if (typeof ref !== 'string') return findItems(ref, pool);
    const same = pool.filter(x => routeKey(x) === ref);
    if (same.length) return same;
    const place = key => key.split(',').filter((_, i) => i !== 2).join(',');
    return pool.filter(x => place(routeKey(x)) === place(ref));
}

function findRoute(ref, pool = routePool()) {
    const found = findRoutes(ref, pool);
    return found.length === 1 ? found[0] : null;
}

function showRoutesNamed(name) {
    const bare = String(name).split('@')[0];
    closeOtherPanels('');
    switchTab('services');
    clearRouteApiFilters();
    currentRouteDomainFilter = '';
    const label = document.getElementById('dd-route-domain-label');
    if (label) label.textContent = t('All Domains');
    document.getElementById('dd-route-domain-btn')?.classList.remove('active');
    document.getElementById('searchRoutes').value = bare;
    filterRouteStatus('all');
    filterProto('all');
}

function openRoute(ref, pool = routePool()) {
    const found = findRoutes(ref, pool);
    if (found.length === 1) {
        openRouteDetail(found[0].name, _protoOf(found[0]), found[0]);
        return true;
    }
    const name = found.length ? found[0].name : typeof ref === 'string' ? decodeURIComponent(ref.split(',')[4] || '').split('::').pop() : String(ref.name || ref.id || '');
    if (found.length) {
        showRoutesNamed(name);
        showToast(t('Several routes are called {name}. Pick one from the list.', { name: String(name).split('@')[0] }), 'info', false);
    } else {
        showToast(t('Route {name} is not in this list', { name: String(name).split('@')[0] }), 'error');
    }
    return false;
}

function switchTab(tab) {
    if (tab !== 'tls') window.pqAside?.();
    document.documentElement.classList.toggle('tm-tab-dashboard', tab === 'dashboard');
    document.documentElement.classList.toggle('tm-stats-here', _statTabSet().has(tab));
    _activeTab = tab;
    document.querySelectorAll('.tab-content').forEach(c => c.classList.remove('active'));
    document.querySelectorAll('.side-nav-item').forEach(i => i.classList.remove('active'));
    document.getElementById('sbtn-' + tab)?.classList.add('active');
    document.getElementById('tab-' + tab)?.classList.add('active');
    if (tab === 'dashboard')     refreshDashboardTab();
    if (tab === 'routemap')      refreshRoutemapTab();
    if (tab === 'services' || tab === 'middlewares') refreshRoutes();
    if (tab === 'live')          refreshLiveView();
    if (tab === 'docker')        refreshDockerTab();
    if (tab === 'kubernetes')    refreshKubernetesTab();
    if (tab === 'swarm')         refreshSwarmTab();
    if (tab === 'nomad')         refreshNomadTab();
    if (tab === 'ecs')           refreshEcsTab();
    if (tab === 'consulcatalog') refreshConsulCatalogTab();
    if (tab === 'redis')         refreshRedisTab();
    if (tab === 'etcd')          refreshEtcdTab();
    if (tab === 'consul')        refreshConsulTab();
    if (tab === 'zookeeper')     refreshZookeeperTab();
    if (tab === 'http_provider') refreshHttpProviderTab();
    if (tab === 'internal')      refreshInternalTab();
    if (tab === 'file_external') refreshFileExternalTab();
    if (tab === 'certs')         refreshCertsTab();
    if (tab === 'tls')           refreshTlsOptionsTab();
    if (tab === 'crowdsec')      refreshCrowdSecTab();
    if (tab === 'plugins')       refreshPluginsTab();
    if (tab === 'static')        openStaticTab();
    if (tab === 'logs')          refreshLogs();
    if (typeof _lgAutoSync === 'function') _lgAutoSync();
    placeStatCards();
    _initMobileFilterBars();
}

function _buildConfigSelectOptions(sel, files, allowNew) {
    sel.innerHTML = `<option value="">${th('Select a file…')}</option>`;
    if (allowNew) {
        const o = document.createElement('option'); o.value = '__new__'; o.textContent = t('+ New file…'); sel.appendChild(o);
    }
    files.forEach(f => { const o = document.createElement('option'); o.value = f; o.textContent = f; sel.appendChild(o); });
}

let _agentConfigFiles = { id: '', files: null, single: false, inflight: null };

function _dropConfigFilesCache() {
    _agentConfigFiles = { id: '', files: null, single: false, inflight: null };
}

function _agentConfigFileNames() {
    const id = _activeAgent ? _activeAgent.id : '';
    if (_agentConfigFiles.id !== id) _agentConfigFiles = { id, files: null, single: false, inflight: null };
    const entry = _agentConfigFiles;
    if (entry.files) return Promise.resolve(entry.files);
    if (!entry.inflight) {
        entry.inflight = agentFetch('/api/configs').then(r => r.json()).then(data => {
            entry.single = data.single === true;
            entry.files = (data.files || []).map(f => f.name).sort();
            return entry.files;
        });
        entry.inflight.catch(() => {}).then(() => { entry.inflight = null; });
    }
    return entry.inflight;
}

async function _populateConfigFileSelect(which) {
    const isRoute = which === 'route';
    const isPluginMw = which === 'pluginMw';
    const isService = which === 'service';
    const wrapId     = isService ? 'svcConfigFileSelectWrap' : isPluginMw ? 'pluginMwFileSelectWrap' : isRoute ? 'configFileSelectWrap' : 'mwConfigFileSelectWrap';
    const selId      = isService ? 'svcConfigFileSelect' : isPluginMw ? 'pluginMwFileSelect' : isRoute ? 'configFileSelect' : 'mwConfigFileSelect';
    const newInputId = isService ? 'newSvcFileName' : isPluginMw ? 'pluginMwNewFileName' : isRoute ? 'newRouteFileName' : 'newMwFileName';
    const wrap    = document.getElementById(wrapId);
    const sel     = document.getElementById(selId);
    const newInput = document.getElementById(newInputId);
    if (!sel) return;
    if (newInput) { newInput.style.display = 'none'; newInput.value = ''; }
    const onChange = isService ? onSvcConfigFileChange : isPluginMw ? onPluginMwFileChange : isRoute ? onRouteConfigFileChange : onMwConfigFileChange;
    if (_activeAgent) {
        if (wrap) wrap.style.display = '';
        try {
            const files = await _agentConfigFileNames();
            _buildConfigSelectOptions(sel, files, !_agentConfigFiles.single);
            sel.value = files.length === 1 ? files[0] : '';
            onChange(sel);
        } catch(e) { console.error('Failed to load agent configs', e); }
    } else {
        const show = MULTI_CONFIG || CONFIG_DIR_SET;
        if (wrap) wrap.style.display = show ? '' : 'none';
        _buildConfigSelectOptions(sel, CONFIG_PATHS_LIST.map(cp => cp.label), CONFIG_DIR_SET);
        const realFiles = [...sel.options].filter(o => o.value && o.value !== '__new__');
        sel.value = realFiles.length === 1 ? realFiles[0].value : '';
        onChange(sel);
    }
}

function _dText(v, cls) {
    return `<span class="d-flat ${cls || ''}">${_esc(String(v))}</span>`;
}

function _dBool(on, yes, no) {
    return `<span class="d-flat ${on ? 'd-on' : 'd-off'}">${_esc(on ? yes || tc('label', 'Yes') : no || tc('label', 'No'))}</span>`;
}

function _dList(items, cls) {
    const list = (items || []).filter(x => x !== undefined && x !== null && x !== '');
    if (!list.length) return '-';
    return `<span class="d-flat ${cls || 'd-off'}">${list.map(x => _esc(String(x))).join(' \u00b7 ')}</span>`;
}

function _dState(state) {
    const s = String(state || '').toLowerCase();
    const dot = s === 'enabled' ? 'status-online' : (s === 'disabled' || s === 'error') ? 'status-offline' : 'status-unknown';
    const cls = s === 'enabled' ? 'd-on' : (s === 'disabled' || s === 'error') ? 'd-bad' : 'd-off';
    const label = s === 'enabled' ? tc('status', 'Enabled') : s === 'disabled' ? tc('status', 'Disabled') : s === 'error' ? tc('status', 'Error')
        : s === 'warning' ? tc('status', 'Warning') : (state || t('Unknown'));
    return `<span class="d-state d-flat ${cls}"><span class="status-dot ${dot}"></span>${_esc(label)}</span>`;
}

function renderSection(title, icon, rows) {
    const rowsHtml = rows.map(([key, val, isHtml]) => {
        const displayVal = isHtml ? val
            : `<span class="font-mono" style="color:var(--text)">${_esc(val)}</span>`;
        return `<div class="detail-key">${_esc(key)}</div><div class="detail-val">${displayVal}</div>`;
    }).join('');
    return `<div class="detail-section">
        <div class="detail-section-header">
            <i class="ph-bold ${icon} sc-sec-icon" style="color:var(--accent)"></i>
            <span class="sc-sec-label">${_esc(title)}</span>
            <span class="sc-sec-rule"></span>
        </div>
        <div class="detail-kv">${rowsHtml}</div>
    </div>`;
}

function renderDetailBlock(title, icon, bodyHtml, badgeHtml) {
    return `<div class="detail-section">
        <div class="detail-section-header">
            <i class="ph-bold ${icon} sc-sec-icon" style="color:var(--accent)"></i>
            <span class="sc-sec-label">${_esc(title)}</span>
            ${badgeHtml || ''}
            <span class="sc-sec-rule"></span>
        </div>
        <div class="detail-body">${bodyHtml}</div>
    </div>`;
}

function _dCount(n) {
    return `<span class="d-n">${tmDigits(n)}</span>`;
}

const _ERR_TEXT_MAX = 600;

async function _serverText(res) {
    let body = '';
    try { body = await res.clone().text(); } catch (e) { return ''; }
    try {
        const data = JSON.parse(body);
        const text = data && (data.error || data.message);
        return typeof text === 'string' ? text.slice(0, _ERR_TEXT_MAX) : '';
    } catch (e) {}
    const type = (res.headers && res.headers.get('Content-Type')) || '';
    return res.status === 503 && type.startsWith('text/plain') ? body.trim().slice(0, _ERR_TEXT_MAX) : '';
}

async function _errText(res, fallback) {
    if (!res || !res.status) return fallback;
    const said = await _serverText(res);
    if (res.status === 502) return said || t('Cannot reach the agent. Check that it is running and reachable.');
    if (res.status === 401) {
        const data = await res.clone().json().catch(() => null);
        if (data && !data.auth_required && data.error) return said;
        tabCacheClear();
        return t('Session expired. Sign in again.');
    }
    if (res.status === 403) {
        const data = await res.clone().json().catch(() => null);
        const known = data && (_TM_CONFIRM_CODES.includes(data.code) || _TM_REFUSAL_CODES.includes(data.code));
        return known && said ? said : t('Not allowed. Your session may have expired.');
    }
    if (said) return said;
    return res.status === 404 ? t('{fallback} (not found)', { fallback }) : `${fallback} (HTTP ${res.status})`;
}


const _TM_CONFIRM_CODES = ['confirm_required', 'confirm_otp_required', 'confirm_invalid', 'confirm_unavailable', 'confirm_rate_limited'];
const _TM_REFUSAL_CODES = ['main_key_required'];

async function _tmConfirmRefusal(res) {
    if (!res || (res.status !== 403 && res.status !== 429)) return null;
    try {
        const data = await res.clone().json();
        return data && _TM_CONFIRM_CODES.includes(data.code) ? data : null;
    } catch (e) {
        return null;
    }
}

let _tmNewToken = '';

function _tmUseToken(token) {
    _tmNewToken = token;
    const meta = document.querySelector('meta[name="csrf-token"]');
    if (meta) meta.content = token;
    document.querySelectorAll('input[name="csrf_token"]').forEach(el => { el.value = token; });
}

const _TM_SIGN_IN_LIMIT = 300000;
let _tmSignInWait = null;

function _tmOpenSignInNews() {
    if (typeof BroadcastChannel !== 'function') return null;
    const base = (document.querySelector('meta[name="tm-base-path"]')?.content || '').replace(/\/$/, '');
    const news = new BroadcastChannel('tm-sign-in:' + base);
    news.onmessage = e => _tmHeardOfSignIn(e.data || {});
    return news;
}

const _tmSignInNews = _tmOpenSignInNews();

function _tmHeardOfSignIn(said) {
    const wait = _tmSignInWait;
    if (said.refused && wait) wait.rest();
    if (typeof said.token !== 'string' || !said.token) return;
    _tmUseToken(said.token);
    if (!wait) return;
    if (!said.again) { wait.rest(); return; }
    _tmSignInNews.postMessage({ seen: true });
    wait.done();
}

function _tmSignInWindow(done) {
    if (!_tmSignInNews || window.navigator.standalone) return null;
    const win = window.open('', '_blank', 'popup,width=520,height=720');
    if (!win) return null;
    win.opener = null;
    const until = Date.now() + _TM_SIGN_IN_LIMIT;
    let over = false;
    const wait = {
        rest() {
            clearInterval(watch);
            _tmReleaseFetches();
        },
        stop() {
            if (over) return;
            over = true;
            _tmSignInWait = null;
            wait.rest();
        },
        done() {
            wait.stop();
            win.close();
            done();
        },
    };
    const watch = setInterval(() => {
        if (Date.now() >= until) wait.rest();
        else if (win.closed && document.hasFocus()) _tmReleaseFetches();
        else if (!_tmFetches.held) _tmHoldFetches();
    }, 500);
    _tmSignInWait = wait;
    _tmHoldFetches().then(() => { if (over) win.close(); else win.location.replace(tmUrl('/auth/oidc/login?reauth=1')); });
    return wait.stop;
}

function _tmTellSignIn() {
    const token = document.querySelector('meta[name="csrf-token"]')?.content || '';
    const here = new URL(window.location.href);
    const again = here.searchParams.get('signed_in_again') === '1';
    if (again) {
        here.searchParams.delete('signed_in_again');
        window.history.replaceState(null, '', here.href);
    }
    if (!_tmSignInNews || !token) return;
    if (again) _tmSignInNews.addEventListener('message', e => { if (e.data && e.data.seen) window.close(); });
    _tmSignInNews.postMessage({ token, again });
}

_tmTellSignIn();

function _tmAskConfirmation(first, submit) {
    return new Promise(resolve => {
        const overlay = document.getElementById('tmConfirmOverlay');
        const form    = document.getElementById('tmConfirmForm');
        const msg     = document.getElementById('tmConfirmMsg');
        const pwWrap  = document.getElementById('tmConfirmPasswordWrap');
        const pw      = document.getElementById('tmConfirmPassword');
        const otpWrap = document.getElementById('tmConfirmOtpWrap');
        const otp     = document.getElementById('tmConfirmOtp');
        const reWrap  = document.getElementById('tmConfirmReauthWrap');
        const reauth  = document.getElementById('tmConfirmReauth');
        const err     = document.getElementById('tmConfirmErr');
        const ok      = document.getElementById('tmConfirmOk');
        const cancel  = document.getElementById('tmConfirmCancel');
        if (!overlay || !form) { resolve(null); return; }
        let info = first.confirm || {};
        let busy = false;
        let stopWaiting = null;
        const paint = (data, showError) => {
            info = data.confirm || info;
            const canType = !!info.password;
            if (msg && (!showError || !canType)) msg.textContent = String(data.error || '');
            if (pwWrap)  pwWrap.style.display  = canType ? '' : 'none';
            if (otpWrap) otpWrap.style.display = canType && (info.otp || data.code === 'confirm_otp_required') ? '' : 'none';
            if (reWrap)  reWrap.style.display  = info.recent_sign_in ? '' : 'none';
            if (ok)      ok.style.display      = canType ? '' : 'none';
            if (err) {
                err.textContent   = showError ? String(data.error || '') : '';
                err.style.display = showError && canType && data.error ? '' : 'none';
            }
        };
        const close = (value) => {
            overlay.style.display = 'none';
            if (pw)  pw.value  = '';
            if (otp) otp.value = '';
            form.onsubmit = null;
            if (reauth) reauth.onclick = null;
            if (stopWaiting) stopWaiting();
            if (cancel) cancel.onclick = null;
            document.removeEventListener('keydown', onKey);
            resolve(value);
        };
        const onKey = e => { if (e.key === 'Escape' && !busy) close(null); };
        if (reauth) reauth.href = tmUrl('/auth/oidc/login?reauth=1');
        paint(first, false);
        if (pw)  pw.value  = '';
        if (otp) otp.value = '';
        overlay.style.display = 'flex';
        setTimeout(() => { if (pwWrap && pwWrap.style.display !== 'none' && pw) pw.focus(); }, 60);
        document.addEventListener('keydown', onKey);
        if (cancel) cancel.onclick = () => { if (!busy) close(null); };
        const attempt = async (extra) => {
            busy = true;
            if (ok) ok.disabled = true;
            let res = null;
            try {
                res = await submit(extra);
            } catch (ex) {
                busy = false;
                if (ok) ok.disabled = false;
                close(Promise.reject(ex));
                return;
            }
            busy = false;
            if (ok) ok.disabled = false;
            const again = await _tmConfirmRefusal(res);
            if (again && again.code !== 'confirm_unavailable') {
                paint(again, true);
                if (otp) otp.value = '';
                if (again.code === 'confirm_invalid' && pw) { pw.value = ''; pw.focus(); }
                else if (otp && otpWrap.style.display !== 'none') otp.focus();
                return;
            }
            close(res);
        };
        form.onsubmit = async (e) => {
            e.preventDefault();
            if (busy || !pw || !pw.value) return;
            if (stopWaiting) stopWaiting();
            const extra = { confirm_password: pw.value };
            if (otp && otpWrap && otpWrap.style.display !== 'none') extra.confirm_otp = otp.value.trim();
            await attempt(extra);
        };
        if (reauth) reauth.onclick = (e) => {
            if (busy) { e.preventDefault(); return; }
            if (stopWaiting) stopWaiting();
            stopWaiting = _tmSignInWindow(() => { if (!busy) attempt(null); });
            if (stopWaiting) e.preventDefault();
        };
    });
}

async function tmConfirmedFetch(url, init) {
    const base = init || {};
    let body = {};
    if (typeof base.body === 'string' && base.body) {
        try { body = JSON.parse(base.body) || {}; } catch (e) { body = {}; }
    }
    const send = (extra) => fetch(url, {
        ...base,
        headers: { ...(base.headers || {}), ...(_tmNewToken ? { 'X-CSRF-Token': _tmNewToken } : {}), 'Content-Type': 'application/json' },
        body: JSON.stringify({ ...body, ...(extra || {}) }),
    });
    const res = await send(null);
    const refusal = await _tmConfirmRefusal(res);
    if (!refusal || refusal.code === 'confirm_rate_limited' || refusal.code === 'confirm_invalid') return res;
    return _tmAskConfirmation(refusal, send);
}


function _passwordError(pw, isNew) {
    if (pw.length < 8) {
        return isNew ? t('New password must be at least 8 characters.') : t('Password must be at least 8 characters.');
    }
    if (new TextEncoder().encode(pw).length > 72) {
        return isNew
            ? t('New password must be 72 bytes or fewer, which is the bcrypt limit. Accented and non-Latin characters take more than one byte each.')
            : t('Password must be 72 bytes or fewer, which is the bcrypt limit. Accented and non-Latin characters take more than one byte each.');
    }
    return null;
}


function _netErrText(err, fallback) {
    const msg = String((err && err.message) || err || '');
    if (/Failed to fetch|NetworkError|Load failed/i.test(msg)) {
        return t('No response from Traefik Manager. Check that it is still running.');
    }
    return msg ? `${fallback}: ${msg.slice(0, 200)}` : fallback;
}


const REFRESH_SPIN_MIN_MS = 400;
const _refreshCallRe = /^\s*(refresh\w*)\((true|false|)\)\s*;?\s*$/;

function _refreshCall(el) {
    const m = _refreshCallRe.exec(el.getAttribute('onclick') || '');
    const fn = m && globalThis[m[1]];
    return typeof fn === 'function' ? () => (m[2] ? fn(m[2] === 'true') : fn()) : null;
}

function _refreshSpinTarget(el) {
    const btn = el && el.closest ? el.closest('button[onclick]') : null;
    if (!btn || !btn.querySelector('.ph-arrows-clockwise')) return null;
    return _refreshCall(btn) ? btn : null;
}

function _spinRefreshButton(btn) {
    const icon = btn.querySelector('.ph-arrows-clockwise');
    const run = _refreshCall(btn);
    let result;
    btn.disabled = true;
    if (icon) icon.classList.add('animate-spin');
    try { result = run(); } catch (e) { console.error('refresh failed:', e); }
    const done = Promise.allSettled([Promise.resolve(result), new Promise(r => setTimeout(r, REFRESH_SPIN_MIN_MS))]);
    done.then(() => {
        btn.disabled = false;
        if (icon) icon.classList.remove('animate-spin');
    });
    return done;
}

document.addEventListener('click', e => {
    const btn = _refreshSpinTarget(e.target);
    if (!btn || btn.disabled) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    _spinRefreshButton(btn);
}, true);

const TAB_CACHE_PREFIX = 'tm.tab.';
const _tabCacheHydrated = new Set();

function _tabCacheKey(name) {
    const who = (typeof _activeAgent !== 'undefined' && _activeAgent) ? _activeAgent.id : 'host';
    return TAB_CACHE_PREFIX + (window._tmAssetVersion || '0') + '.' + who + '.' + name;
}

function tabCacheGet(name) {
    try {
        const raw = sessionStorage.getItem(_tabCacheKey(name));
        return raw ? JSON.parse(raw) : null;
    } catch (_) { return null; }
}

function _tabCacheKeys(suffix) {
    const out = [];
    try {
        for (let i = 0; i < sessionStorage.length; i++) {
            const k = sessionStorage.key(i);
            if (k && k.startsWith(TAB_CACHE_PREFIX) && (!suffix || k.endsWith('.' + suffix))) out.push(k);
        }
    } catch (_) {}
    return out;
}

function tabCacheDrop(name) {
    _tabCacheKeys(name).forEach(k => { try { sessionStorage.removeItem(k); } catch (_) {} });
}

function tabCacheClear() {
    tabCacheDrop('');
    _tabCacheHydrated.clear();
}

function tabCacheForgetAll() {
    if (typeof agentLinkBar === 'function') agentLinkBar('');
    _tabCacheHydrated.clear();
}

function tabCachePut(name, data) {
    let raw;
    try { raw = JSON.stringify(data); } catch (_) { return false; }
    const key = _tabCacheKey(name);
    for (let attempt = 0; attempt < 2; attempt++) {
        try { sessionStorage.setItem(key, raw); return true; }
        catch (_) { tabCacheDrop('crowdsec'); }
    }
    return false;
}

function tabCacheHydrate(name, paint) {
    const key = _tabCacheKey(name);
    if (_serverOffline() || _tabCacheHydrated.has(key)) return false;
    const data = tabCacheGet(name);
    if (data === null) return false;
    _tabCacheHydrated.add(key);
    try { paint(data); } catch (e) { console.error('tabCacheHydrate failed:', e); return false; }
    return true;
}


function _esc(s) {
    return String(s == null ? '' : s).replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;').replace(/"/g,'&quot;').replace(/'/g,'&#39;');
}

function _jsArg(v) {
    return _esc(JSON.stringify(v == null ? '' : String(v)));
}

function _parseDomainList(raw) {
    const out = [];
    (Array.isArray(raw) ? raw : [raw]).forEach(item => {
        String(item == null ? '' : item).split(/[\s,]+/).forEach(part => {
            const d = part.trim().toLowerCase();
            if (d && !out.includes(d)) out.push(d);
        });
    });
    return out;
}

let _backdropMd = null;
function _onBackdropClick(e, fn) {
    if (e.target === e.currentTarget && _backdropMd === e.currentTarget) fn();
}

let _currentVersion = null;

function toggleLiveDd(id) {
    const menu = document.getElementById(id + '-menu');
    const btn  = document.getElementById(id + '-btn');
    const isOpen = menu.classList.contains('open');
    document.querySelectorAll('.live-dd-menu.open').forEach(m => m.classList.remove('open'));
    document.querySelectorAll('.live-dd-btn-inner.open').forEach(b => b.classList.remove('open'));
    if (!isOpen) { menu.classList.add('open'); btn.classList.add('open'); }
}

async function refreshStorageBanner() {
    const el = document.getElementById('storageBanner');
    if (!el) return;
    let problems = [];
    try {
        const res = await fetch('/api/storage/status', { headers: { 'X-Requested-With': 'fetch' } });
        if (!res.ok) return;
        problems = (await res.json()).problems || [];
    } catch (e) {
        return;
    }
    if (!problems.length) { el.style.display = 'none'; el.innerHTML = ''; return; }
    el.style.display = 'block';
    el.innerHTML = `<div class="flex items-start gap-2">
            <i class="ph-bold ph-warning-octagon flex-shrink-0 mt-0.5" style="color:var(--red)"></i>
            <div class="text-xs">
                <div class="font-semibold" style="color:var(--text)">${th('Storage is not writable')}</div>
                <div class="mt-1" style="color:var(--muted)">${th('Settings, backups and scheduled checks will not survive a restart. Check the volume or bind mount for:')}</div>
                ${problems.map(p => `<div class="mt-1 font-mono" style="color:var(--muted)">${_esc(p.label)}: ${_esc(p.path)} <span style="opacity:.75">(${_esc(p.error)})</span></div>`).join('')}
            </div>
        </div>`;
}

let _tmAuthLost = false;

const _tmFetches = { open: 0, held: null, release: null, idle: [] };

function _tmHoldFetches() {
    if (!_tmFetches.held) _tmFetches.held = new Promise(resolve => { _tmFetches.release = resolve; });
    const idle = _tmFetches.open ? new Promise(resolve => _tmFetches.idle.push(resolve)) : Promise.resolve();
    return Promise.race([idle, new Promise(resolve => setTimeout(resolve, 5000))]);
}

function _tmReleaseFetches() {
    const release = _tmFetches.release;
    _tmFetches.held = _tmFetches.release = null;
    if (release) release();
}

function _tmCounted(run) {
    const go = () => {
        _tmFetches.open++;
        return run().finally(() => {
            _tmFetches.open--;
            if (!_tmFetches.open) _tmFetches.idle.splice(0).forEach(resolve => resolve());
        });
    };
    return _tmFetches.held ? _tmFetches.held.then(go) : go();
}

let _tmLockedShown = false;

function _showLockedNotice(text) {
    const el = document.getElementById('storageBanner');
    if (!el || !text) return;
    _tmLockedShown = true;
    el.style.display = 'block';
    el.innerHTML = `<div class="flex items-start gap-2">
            <i class="ph-bold ph-warning-octagon flex-shrink-0 mt-0.5" style="color:var(--red)"></i>
            <div class="text-xs">
                <div class="font-semibold" style="color:var(--text)">${th('The settings cannot be read')}</div>
                <div class="mt-1" style="color:var(--muted)">${_esc(text)}</div>
            </div>
        </div>`;
}

let _tmBusyAsked = null;

function _askBusyAgain(text) {
    if (typeof _confirmWith !== 'function') return Promise.resolve(false);
    if (!_tmBusyAsked) {
        _tmBusyAsked = _confirmWith({ title: t('Not saved yet'), message: text, okLabel: tc('button', 'Try again') }).then(r => r.ok);
        _tmBusyAsked.finally(() => { _tmBusyAsked = null; });
    }
    return _tmBusyAsked;
}

async function _afterUnavailable(res, send, method) {
    const data = await res.clone().json().catch(() => null);
    if (!data) return res;
    if (data.code === 'settings_unreadable') _showLockedNotice(data.error);
    if (data.code !== 'edit_busy' || method === 'GET') return res;
    return await _askBusyAgain(data.error) ? send() : res;
}

const TM_BASE = (document.querySelector('meta[name="tm-base-path"]')?.content || '').replace(/\/$/, '');

function tmUrl(path) {
    if (!TM_BASE) return path;
    if (typeof path !== 'string' || !path.startsWith('/')) return path;
    if (path === TM_BASE || path.startsWith(TM_BASE + '/')) return path;
    return TM_BASE + path;
}

function tmWebUrl(u) {
    return /^https?:\/\/\S/i.test(String(u || '').trim()) ? String(u).trim() : '';
}

function tmIconUrl(slug) {
    const name = String(slug || '').toLowerCase().replace(/[^a-z0-9-]/g, '');
    return name ? tmUrl('/api/dashboard/icon/' + name) : '';
}

function _tmAppPath(pathname) {
    if (TM_BASE && pathname.startsWith(TM_BASE)) return pathname.slice(TM_BASE.length) || '/';
    return pathname;
}

function _tmHandleAuthLoss() {
    if (_tmAuthLost) return;
    _tmAuthLost = true;
    const here = _tmAppPath(window.location.pathname) + window.location.search;
    window.location.href = tmUrl('/login') + '?next=' + encodeURIComponent(here);
}

const _tmWay = { lost: false, timer: null, ask: null, talk: typeof BroadcastChannel === 'function' ? new BroadcastChannel('tm-way') : null, waiting: [], second: null };

function _tmWayIdle() {
    const kept = Number(localStorage.getItem('tmWayIdle'));
    return kept >= 10 && kept <= 3600 ? kept : 180;
}

function _tmWayMinutes() {
    const n = Math.max(1, Math.ceil(_tmWayIdle() / 60));
    return tn('about {n} minute', 'about {n} minutes', n, { n: tmNumber(n) });
}

function _tmWayPaint(on) {
    let box = document.getElementById('tmWayLost');
    if (!on) {
        box?.remove();
        document.removeEventListener('keydown', _tmWayHold, true);
        document.removeEventListener('focusin', _tmWayHold);
        return;
    }
    if (box) return;
    box = document.createElement('div');
    box.id = 'tmWayLost';
    box.setAttribute('role', 'alertdialog');
    box.setAttribute('aria-modal', 'true');
    box.setAttribute('aria-labelledby', 'tmWayTitle');
    box.setAttribute('aria-describedby', 'tmWayText');
    box.innerHTML = `<div class="way-card" tabindex="-1"><h2 id="tmWayTitle"><i class="ph-bold ph-plugs" aria-hidden="true"></i> ${th('Waiting for a new connection')}</h2>`
        + `<p id="tmWayText">${th('Your browser still uses an old connection. Close this browser completely and open it again, or leave this page alone for {time}. It comes back by itself.', { time: _tmWayMinutes() })}</p>`
        + `<p>${th('Does it take longer? Then close the tabs of other sites behind this Traefik too. With a wildcard certificate they can share the old connection.')}</p>`
        + `<p>${th('Until then a reload or a new tab shows only a white page with {text}.', { text: tmHtml('<b dir="ltr">Misdirected Request</b>') })}</p></div>`;
    document.body.appendChild(box);
    document.addEventListener('keydown', _tmWayHold, true);
    document.addEventListener('focusin', _tmWayHold);
    box.firstElementChild.focus();
}

function _tmWayHold(e) {
    const card = document.getElementById('tmWayLost')?.firstElementChild;
    if (!card || e.type === 'keydown' && e.key !== 'Tab' || e.type === 'focusin' && card.contains(e.target)) return;
    if (e.type === 'keydown') e.preventDefault();
    card.focus();
}
function _tmWayQuiet(tell) {
    if (_tmWay.lost) return;
    _tmWay.lost = true;
    if (tell) _tmWay.talk?.postMessage('lost');
    _tmWayPaint(true);
    clearTimeout(_tmWay.timer);
    _tmWay.timer = setTimeout(_tmWayTry, (_tmWayIdle() + 8) * 1000);
}

function _tmWayBack(tell) {
    if (!_tmWay.lost) return;
    _tmWay.lost = false;
    clearTimeout(_tmWay.timer);
    if (tell) _tmWay.talk?.postMessage('back');
    _tmWayPaint(false);
    _tmWay.waiting.splice(0).forEach(done => done());
}

async function _tmWayOpen() {
    try { return (await _tmWay.ask(tmUrl('/api/way/' + '0'.repeat(32)), { cache: 'no-store' })).status !== 421; } catch (e) { return false; }
}

function _tmWaySecond() {
    return _tmWay.second ||= new Promise(done => setTimeout(done, _tmWay.wait ?? 3000)).then(_tmWayOpen).then(open => {
        _tmWay.second = null;
        if (!open) _tmWayQuiet(true);
        return open;
    });
}

async function _tmWayTry() {
    if (await _tmWayOpen()) { _tmWayBack(true); return; }
    _tmWay.timer = setTimeout(_tmWayTry, (_tmWayIdle() + 8) * 1000);
}

function _tmWayAgain() {
    return _tmWay.lost ? new Promise(done => _tmWay.waiting.push(done)) : Promise.resolve();
}

if (_tmWay.talk) _tmWay.talk.onmessage = e => { if (e.data === 'lost') _tmWayQuiet(false); else if (e.data === 'back') _tmWayBack(false); };

(function () {
    const orig = window.fetch;
    _tmWay.ask = (input, init) => orig.call(window, input, init);
    window.fetch = function (input, init) {
        if (_tmWay.lost) return Promise.reject(new TypeError('waiting for a new connection'));
        if (typeof input === 'string') input = tmUrl(input);
        const send = () => _tmCounted(() => orig.call(window, input, init)).then(res => (res.status === 503 && typeof input === 'string'
            ? _afterUnavailable(res, send, String((init && init.method) || 'GET').toUpperCase()) : res));
        const twice = res => res.status !== 421 ? res : _tmWaySecond().then(open => open ? send().then(again => { if (again.status === 421) _tmWayQuiet(true); return again; }) : res);
        return send().then(twice).then(res => {
            if (typeof _agentLinkSeen === 'function') _agentLinkSeen(input, res);
            if (_tmLockedShown && res.ok && typeof input === 'string' && _tmAppPath(input).startsWith('/api/routes')) {
                _tmLockedShown = false;
                refreshStorageBanner();
            }
            if (res.status !== 401) return res;
            let url = '';
            try { url = new URL(typeof input === 'string' ? input : input.url, window.location.origin).pathname; }
            catch (e) { url = String(input || ''); }
            const path = _tmAppPath(url);
            if (!path.startsWith('/api/') || _tmAppPath(window.location.pathname).startsWith('/login')) return res;
            if (!path.startsWith('/api/agents/proxy/')) {
                _tmHandleAuthLoss();
                return res;
            }
            return res.clone().json().catch(() => null).then(body => {
                if (!body || body.auth_required) _tmHandleAuthLoss();
                return res;
            });
        });
    };
})();

let _shortcutsPanelOpen = false;

function toggleShortcutsPanel() {
    const panel = document.getElementById('shortcutsPanel');
    const btn   = document.getElementById('shortcutsBellBtn');
    if (!panel) return;
    _shortcutsPanelOpen = !_shortcutsPanelOpen;
    panel.classList.toggle('open', _shortcutsPanelOpen);
    if (btn) btn.style.color = _shortcutsPanelOpen ? 'var(--accent)' : '';
    if (_shortcutsPanelOpen) {
        const panelW = Math.min(320, window.innerWidth - 16);
        const r = btn && btn.offsetParent ? btn.getBoundingClientRect() : null;
        panel.style.position = 'fixed';
        panel.style.width = panelW + 'px';
        if (r && r.width) {
            panel.style.top  = (r.bottom + 8) + 'px';
            panel.style.left = _panelLeftUnder(r, panelW) + 'px';
        } else {
            panel.style.top  = Math.max(24, Math.round(window.innerHeight * 0.14)) + 'px';
            panel.style.left = Math.round((window.innerWidth - panelW) / 2) + 'px';
        }
    }
}

function _isTyping() {
    const t = document.activeElement?.tagName;
    return t === 'INPUT' || t === 'TEXTAREA' || t === 'SELECT' || document.activeElement?.isContentEditable;
}

function _closeTopModal() {
    const modals = [
        ['tlsOptionsModal', closeTlsOptionModal],
        ['pqPanel', window.pqClose],
        ['csBanModal', window.closeCsBanModal],
        ['mwTplPanel', window.closeTemplatesPanel],
        ['pluginForm', window.closePluginForm],
        ['trustedIpsModal', window.closeTrustedIpsModal],
        ['appModal', closeModal],
        ['mwModal', closeMwModal],
        ['settingsModal', closeSettingsModal],
        ['ipDiagModal', closeIpDiagModal],
        ['rmEditModal', window.rmCloseEditModal],
        ['rmGroupsModal', window.rmCloseGroupsModal],
    ];
    for (const [id, close] of modals) {
        const el = document.getElementById(id);
        const shown = el && (el.classList.contains('detail-panel')
            ? el.classList.contains('open')
            : getComputedStyle(el).display !== 'none');
        if (shown && typeof close === 'function') {
            close();
            return true;
        }
    }
    return false;
}

const THEMES = ['dark', 'light', 'system'];

function applyTheme(theme) {
    TMLook.apply({ mode: theme, themePreset: tmPref('themePreset'), accentColor: tmPref('accentColor'), contrast: tmPref('contrast') });
}

const TM_PREF_DEFAULTS = {
    showStatCards: true, compactStatCards: false, showEntrypoints: true, showPqCard: true,
    showDocsLink: true, showApiLink: false, showShortcutsBtn: true,
    showIpDiagBtn: true, showTraefikBadge: true, showTmBadge: true,
    showLangPicker: true,
    showRouteIcons: false,
    routeViewMode: 'grid', mwViewMode: 'grid', svcViewMode: 'grid',
    statBarScope: 'all',
    dashPodDensity: 'list',
    layoutMode: 'fluid',
    themePreset: 'default', accentColor: '', contrast: 'normal', density: 'comfortable',
    navOrder: [], navPinned: [], navHidden: [], navFoldProviders: false, startTab: '',
    dashColumns: 'auto', dashFields: ['domain', 'status'],
    logsAutoRefresh: false,
};

let _prefSaveTimer = null;
let _prefPending = {};
let _prefQueue = Promise.resolve();
let _prefLeaving = false;
const _prefWaiting = {};

function tmPref(key) {
    const server = window.TM_UI_PREFS || {};
    if (Object.prototype.hasOwnProperty.call(server, key)) return server[key];
    const local = localStorage.getItem(key);
    if (local !== null) {
        const dflt = TM_PREF_DEFAULTS[key];
        return typeof dflt === 'boolean' ? local !== 'false' : local;
    }
    return TM_PREF_DEFAULTS[key];
}

function syncThemeButtons(theme) {
    ['dark', 'light', 'system'].forEach(t => {
        const b = document.getElementById('theme-opt-' + t);
        if (b) b.className = 'proto-btn' + (t === theme ? ' active-http' : '');
    });
}

function tmSetPref(key, value) {
    window.TM_UI_PREFS = window.TM_UI_PREFS || {};
    window.TM_UI_PREFS[key] = value;
    if (!Array.isArray(value)) localStorage.setItem(key, String(value));
    _prefPending[key] = value;
    _prefWaiting[key] = value;
    TMLook.wait(_prefWaiting);
    clearTimeout(_prefSaveTimer);
    _prefSaveTimer = setTimeout(_tmFlushPrefs, 400);
}

function _tmFlushPrefs(leaving) {
    clearTimeout(_prefSaveTimer);
    if (leaving === true) _prefLeaving = true;
    const payload = _prefLeaving ? { ..._prefWaiting } : _prefPending;
    _prefPending = {};
    if (_prefLeaving) _tmSendPrefs(payload);
    else _prefQueue = _prefQueue.then(() => _prefLeaving ? null : _tmSendPrefs(payload));
}

async function _tmSendPrefs(payload) {
    const newest = Object.fromEntries(Object.entries(payload).filter(([key, value]) => _prefWaiting[key] === value));
    if (!Object.keys(newest).length) return;
    try {
        const res = await _sayRefused(await fetch('/api/settings/ui', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
            body: JSON.stringify({ ui_prefs: newest }),
            keepalive: _prefLeaving
        }));
        if (res.status === 401) return;
    } catch (_) {
        if (_prefLeaving) return;
        showToast(t('Could not save the setting'), 'error');
    }
    Object.keys(newest).forEach(key => { if (_prefWaiting[key] === newest[key]) delete _prefWaiting[key]; });
    TMLook.wait(_prefWaiting);
}

function _tmPageBack() {
    if (!_prefLeaving) return;
    _prefLeaving = false;
    _prefPending = { ..._prefWaiting };
    _tmFlushPrefs();
}

function _tmAdoptLocalPrefs() {
    const server = window.TM_UI_PREFS || {};
    if (Object.keys(server).length) return;
    const adopted = {};
    Object.keys(TM_PREF_DEFAULTS).forEach(k => {
        const v = localStorage.getItem(k);
        if (v === null) return;
        const dflt = TM_PREF_DEFAULTS[k];
        adopted[k] = typeof dflt === 'boolean' ? v !== 'false' : v;
    });
    if (!Object.keys(adopted).length) return;
    window.TM_UI_PREFS = adopted;
    fetch('/api/settings/ui', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
        body: JSON.stringify({ ui_prefs: adopted })
    }).catch(() => {});
}

function _tmSyncViewIcons() {
    [['svcViewIcon', 'svcViewMode'], ['mwViewIcon', 'mwViewMode'], ['routeViewIcon', 'routeViewMode']]
        .forEach(([iconId, key]) => {
            const icon = document.getElementById(iconId);
            if (icon) icon.className = tmPref(key) === 'grid' ? 'ph-bold ph-list' : 'ph-bold ph-squares-four';
        });
}

async function _sayRefused(res) {
    if (res && !res.ok && res.status !== 401) showToast(await _errText(res, t('Could not save the setting')), 'error');
    return res;
}

function setTheme(theme) {
    window.TM_DEFAULT_THEME = theme;
    applyTheme(theme);
    syncThemeButtons(theme);
    fetch('/api/settings/theme', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
        body: JSON.stringify({ default_theme: theme }),
        keepalive: true
    }).then(_sayRefused).catch(() => showToast(t('Could not save the setting'), 'error'));
}

function toggleLangMenu() {
    const menu = document.getElementById('langPickerMenu');
    if (!menu) return;
    const opening = !menu.classList.contains('open');
    document.querySelectorAll('.notif-panel.open').forEach(p => p.classList.remove('open'));
    if (opening) menu.classList.add('open');
}

function toggleSettingsLangMenu(force) {
    const menu = document.getElementById('langSelectMenu');
    if (!menu) return;
    const open = force === undefined ? !menu.classList.contains('open') : force;
    menu.classList.toggle('open', open);
    document.getElementById('langSelectBtn')?.setAttribute('aria-expanded', String(open));
    if (!open) return;
    const btn = document.getElementById('langSelectBtn').getBoundingClientRect();
    const box = (menu.closest('.modal-panel') || document.documentElement).getBoundingClientRect();
    const below = Math.min(box.bottom, window.innerHeight) - btn.bottom - 12;
    const above = btn.top - Math.max(box.top, 0) - 12;
    const up = below < 240 && above > below;
    menu.classList.toggle('up', up);
    menu.style.maxHeight = Math.max(120, Math.min(300, up ? above : below)) + 'px';
    const active = menu.querySelector('.lang-row.active');
    menu.scrollTop = active ? Math.max(0, active.offsetTop - (menu.clientHeight - active.offsetHeight) / 2) : 0;
}

document.addEventListener('click', e => {
    const wrap = document.getElementById('langPickerWrap');
    if (wrap && !wrap.contains(e.target)) {
        document.getElementById('langPickerMenu')?.classList.remove('open');
    }
    const select = document.getElementById('langSelectWrap');
    if (select && !select.contains(e.target)) toggleSettingsLangMenu(false);
});

document.addEventListener('keydown', e => {
    if (e.key === 'Escape' && document.getElementById('langSelectMenu')?.classList.contains('open')) {
        e.stopPropagation();
        toggleSettingsLangMenu(false);
    }
}, true);

function _tmLanguageUrl() {
    const tags = window.TM_LANGUAGE_TAGS || [];
    let path = _tmAppPath(window.location.pathname);
    const first = path.split('/')[1] || '';
    if (tags.includes(first)) path = path.slice(first.length + 1) || '/';
    const params = new URLSearchParams(window.location.search);
    params.delete('lang');
    const query = params.toString();
    return tmUrl(path) + (query ? '?' + query : '') + window.location.hash;
}

function setLanguage(tag) {
    const value = tag || '';
    document.getElementById('langPickerMenu')?.classList.remove('open');
    if (value === (window.TM_LANGUAGE || '')) return;
    fetch('/api/settings/language', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
        body: JSON.stringify({ default_language: value })
    })
        .then(async r => {
            if (!r.ok) { showToast(await _errText(r, t('Could not save the language')), 'error'); return; }
            const d = await r.json();
            if (!d.success) throw new Error(d.error || t('save failed'));
            window.TM_LANGUAGE = d.default_language;
            window.location.href = _tmLanguageUrl();
        })
        .catch(() => showToast(t('Could not save the language'), 'error'));
}

const _autofillAllowed = new Set(['pwCurrent', 'pwNew', 'pwConfirm', 'otpVerifyCode']);

function _guardAutofillField(el) {
    el.dataset.afGuarded = '1';
    if (el.type === 'hidden' || _autofillAllowed.has(el.id)) return;
    el.setAttribute('autocomplete', el.type === 'password' ? 'new-password' : 'off');
    el.setAttribute('data-lpignore', 'true');
    el.setAttribute('data-1p-ignore', 'true');
    el.setAttribute('data-form-type', 'other');
}

function _sweepAutofillGuard() {
    document.querySelectorAll('input:not([data-af-guarded]), textarea:not([data-af-guarded]), select:not([data-af-guarded])')
        .forEach(_guardAutofillField);
    document.querySelectorAll('form:not([data-af-guarded])').forEach(f => {
        f.dataset.afGuarded = '1';
        f.setAttribute('autocomplete', 'off');
    });
}

let _afSweepQueued = false;

function _queueAutofillSweep() {
    if (_afSweepQueued) return;
    _afSweepQueued = true;
    requestAnimationFrame(() => {
        _afSweepQueued = false;
        _sweepAutofillGuard();
    });
}

function _initAutofillGuard() {
    _sweepAutofillGuard();
    new MutationObserver(_queueAutofillSweep)
        .observe(document.documentElement, { childList: true, subtree: true });
}

let _pwaInstallPrompt = null;

function installPWA() {
    if (!_pwaInstallPrompt) return;
    _pwaInstallPrompt.prompt();
    _pwaInstallPrompt.userChoice.then(choice => {
        if (choice.outcome === 'accepted') {
            _pwaInstallPrompt = null;
            document.getElementById('pwaInstallBtn')?.classList.add('hidden');
        }
    });
}

function _emptyMountState({ icon, title, description, steps, note }) {
    const stepHtml = steps.map((step, i) => `
        <div class="text-start" style="max-width:480px;margin:0 auto">
            <p class="text-xs mb-2" style="color:var(--muted)">${steps.length > 1 ? `<span class="font-bold" style="color:var(--text)">${th('Step {n}.', { n: i + 1 })}</span> ` : ''}${step.html}</p>
            <div class="relative rounded-lg overflow-hidden" style="background:var(--input-bg);border:1px solid var(--border)">
                <pre class="text-xs font-mono px-4 py-3 pe-16 leading-relaxed overflow-x-auto" style="color:var(--accent);white-space:pre">${_esc(step.code)}</pre>
                <button onclick="_copyCode(this, ${_jsArg(step.code)})"
                    class="absolute top-2 end-2 flex items-center gap-1 text-xs px-2 py-1 rounded"
                    style="background:var(--btn-secondary-bg);border:1px solid var(--border);color:var(--muted);cursor:pointer;transition:all 0.15s"
                    onmouseover="this.style.borderColor='var(--accent)';this.style.color='var(--accent)'"
                    onmouseout="this.style.borderColor='var(--border)';this.style.color='var(--muted)'">
                    <i class="ph-bold ph-copy text-sm"></i> ${thc('button', 'Copy')}
                </button>
            </div>
        </div>`).join('<div style="height:12px"></div>');

    const noteHtml = note ? `<p class="text-xs mt-4" style="color:var(--muted);opacity:0.7"><i class="ph-bold ph-info me-1"></i>${note}</p>` : '';

    return `<div class="text-center py-12 px-4 rounded-xl" style="border:1px solid var(--border)">
        <i class="ph-light ${icon} text-5xl block mb-3 opacity-30" style="color:var(--muted)"></i>
        <p class="font-semibold mb-2" style="color:var(--text)">${title}</p>
        <p class="text-xs mb-6" style="color:var(--muted);max-width:400px;margin:0 auto 24px">${description}</p>
        <div class="space-y-3">${stepHtml}</div>
        ${noteHtml}
    </div>`;
}

function _writeClipboard(text) {
    if (navigator.clipboard && navigator.clipboard.writeText) return navigator.clipboard.writeText(text);
    const area = document.createElement('textarea');
    area.value = text;
    area.style.position = 'fixed';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.select();
    const copied = document.execCommand('copy');
    area.remove();
    return copied ? Promise.resolve() : Promise.reject(new Error('copy'));
}

function _copyFailed() {
    showToast(navigator.clipboard ? t('Could not copy - select the text and copy it manually')
        : t('Copying needs HTTPS or localhost - select the text and copy it manually'), 'error');
}

function _copyCode(btn, text) {
    _writeClipboard(text).then(() => {
        const orig = btn.innerHTML;
        btn.innerHTML = `<i class="ph-bold ph-check text-sm"></i> ${thc('label', 'Copied')}`;
        btn.style.color      = 'var(--green)';
        btn.style.borderColor = 'var(--green)';
        setTimeout(() => {
            btn.innerHTML      = orig;
            btn.style.color      = 'var(--muted)';
            btn.style.borderColor = 'var(--border)';
        }, 2000);
    }).catch(_copyFailed);
}

let _tlsOptionsCache = { server: null, list: null, inflight: null };
let _tlsOptionsTurn = 0;

function _dropTlsOptionsCache() {
    _tlsOptionsCache = { server: null, list: null, inflight: null };
}

function _tlsOptionNames() {
    const server = (typeof _activeAgent !== 'undefined' && _activeAgent) ? _activeAgent.id : '';
    if (_tlsOptionsCache.server !== server) _tlsOptionsCache = { server, list: null, inflight: null };
    const entry = _tlsOptionsCache;
    if (entry.list) return Promise.resolve(entry.list);
    if (!entry.inflight) {
        entry.inflight = fetch('/api/tls-options' + (server ? '?server=' + encodeURIComponent(server) : ''))
            .then(r => r.json()).then(opts => {
                entry.list = (Array.isArray(opts) ? opts : []).map(o => o.name).filter(Boolean);
                const own = (Array.isArray(opts) ? opts : []).find(o => o.name === 'default');
                entry.strict = !!own && pqClass(own.minVersion, own.curvePreferences) === 'strict';
                return entry.list;
            });
        entry.inflight.catch(() => {}).then(() => { entry.inflight = null; });
    }
    return entry.inflight;
}

function pqDefaultStrict(ready) {
    const server = (typeof _activeAgent !== 'undefined' && _activeAgent) ? _activeAgent.id : '';
    if (_tlsOptionsCache.server === server && _tlsOptionsCache.list) return !!_tlsOptionsCache.strict;
    if (!_tlsOptionsCache.tried || _tlsOptionsCache.server !== server) {
        const wait = _tlsOptionNames();
        _tlsOptionsCache.tried = true;
        wait.then(ready).catch(() => {});
    }
    return false;
}

async function _populateTlsOptionsSelect() {
    const sel = document.getElementById('tlsOptionsProfileSelect');
    if (!sel) return;
    const turn = ++_tlsOptionsTurn;
    try {
        const names = await _tlsOptionNames();
        if (turn === _tlsOptionsTurn) _drawTlsOptions(sel, names, sel.value);
    } catch(e) {}
}

function _drawTlsOptions(sel, names, chosen) {
    const all = chosen && !names.includes(chosen) ? [...names, chosen] : names;
    sel.innerHTML = `<option value="">${th('None (default)')}</option>${all.map(n => `<option value="${_esc(n)}">${_esc(n)}</option>`).join('')}`;
    sel.value = chosen;
}

function _startTlsOptionsSelect(chosen) {
    const sel = document.getElementById('tlsOptionsProfileSelect');
    const server = (typeof _activeAgent !== 'undefined' && _activeAgent) ? _activeAgent.id : '';
    const known = _tlsOptionsCache.server === server ? _tlsOptionsCache.list : null;
    _dropTlsOptionsCache();
    if (sel) _drawTlsOptions(sel, known || [], chosen);
}

let _geoEnabled = false, _geoAvailable = false, _geoStatusLoaded = false;
let _geoCache = {};
let _geoMapSvg = null, _geoMapLoading = null;
let _geoTooltipEl = null;

async function loadGeoStatus(force) {
    if (_geoStatusLoaded && !force) return _geoEnabled && _geoAvailable;
    try {
        const r = await fetch('/api/geoip/status').then(r => r.json());
        _geoEnabled = !!r.enabled; _geoAvailable = !!r.available;
    } catch(_) { _geoEnabled = false; _geoAvailable = false; }
    _geoStatusLoaded = true;
    return _geoEnabled && _geoAvailable;
}

const GEO_LOOKUP_BATCH = 5000;
const _geoNames = {};

async function geoAggregate(ips) {
    if (!_geoEnabled || !_geoAvailable) return {};
    const uniq = [...new Set(ips.filter(Boolean))];
    const need = uniq.filter(ip => !(ip in _geoCache));
    const counts = {};
    for (let i = 0; i < need.length; i += GEO_LOOKUP_BATCH) {
        try {
            const r = await fetch('/api/geoip/lookup', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
                body: JSON.stringify({ ips: need.slice(i, i + GEO_LOOKUP_BATCH), aggregate: true })
            }).then(r => r.json());
            if (r.available === false) { _geoAvailable = false; break; }
            Object.entries(r.codes || {}).forEach(([ip, cc]) => { _geoCache[ip] = { country_code: cc }; });
            Object.entries(r.counts || {}).forEach(([cc, v]) => {
                const e = counts[cc] || (counts[cc] = { count: 0, country: v.country });
                e.count += v.count;
                if (v.country) _geoNames[cc] = v.country;
            });
        } catch (_) { break; }
    }
    need.forEach(ip => { if (!(ip in _geoCache)) _geoCache[ip] = null; });
    return counts;
}

async function geoLookup(ips) {
    if (!_geoEnabled || !_geoAvailable) return {};
    const uniq = [...new Set(ips.filter(Boolean))];
    const need = uniq.filter(ip => !(ip in _geoCache));
    for (let i = 0; i < need.length; i += GEO_LOOKUP_BATCH) {
        const batch = need.slice(i, i + GEO_LOOKUP_BATCH);
        try {
            const r = await fetch('/api/geoip/lookup', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
                body: JSON.stringify({ ips: batch })
            }).then(r => r.json());
            const res = r.results || {};
            batch.forEach(ip => { _geoCache[ip] = res[ip] || null; });
            if (r.available === false) { _geoAvailable = false; break; }
        } catch(_) { break; }
    }
    const out = {};
    uniq.forEach(ip => { if (_geoCache[ip]) out[ip] = _geoCache[ip]; });
    return out;
}

function _flagEmoji(cc) {
    if (!cc || cc.length !== 2) return '';
    try { return '<span class="tm-flag">' + _esc(String.fromCodePoint(...[...cc.toUpperCase()].map(c => 0x1F1E6 + c.charCodeAt(0) - 65))) + '</span>'; }
    catch(_) { return ''; }
}

function _geoCountryCounts(ips) {
    const counts = {};
    ips.forEach(ip => {
        const g = _geoCache[ip];
        if (g && g.country_code) {
            const cc = g.country_code;
            if (!counts[cc]) counts[cc] = { count: 0, name: g.country_name || _geoNames[cc] || cc };
            counts[cc].count++;
        }
    });
    return counts;
}

async function _ensureWorldMap() {
    if (_geoMapSvg) return _geoMapSvg;
    if (!_geoMapLoading) {
        _geoMapLoading = fetch('/static/world-map.svg').then(r => r.text()).then(t => { _geoMapSvg = t; return t; }).catch(() => { _geoMapLoading = null; return null; });
    }
    return _geoMapLoading;
}

function _geoTooltip() {
    if (!_geoTooltipEl) {
        _geoTooltipEl = document.createElement('div');
        _geoTooltipEl.className = 'tm-geo-tooltip';
        _geoTooltipEl.style.display = 'none';
        document.body.appendChild(_geoTooltipEl);
    }
    return _geoTooltipEl;
}

async function renderGeoMap(container, countryData, onCountryClick, activeCC) {
    if (!container) return;
    if (_geoTooltipEl) _geoTooltipEl.style.display = 'none';
    const svgText = await _ensureWorldMap();
    if (!svgText) { container.innerHTML = ''; return; }
    container.innerHTML = svgText;
    const svgEl = container.querySelector('svg');
    if (!svgEl) return;
    const counts = Object.values(countryData).map(d => d.count);
    const max = Math.max(1, ...counts);
    svgEl.querySelectorAll('path[data-cc]').forEach(p => {
        const cc = p.getAttribute('data-cc');
        const d  = countryData[cc];
        if (d && d.count > 0) {
            const t = Math.log(d.count + 1) / Math.log(max + 1);
            p.style.fill = 'var(--accent)';
            p.style.fillOpacity = (0.22 + 0.78 * t).toFixed(3);
            p.classList.add('tm-geo-active');
            if (activeCC && cc === activeCC) p.classList.add('tm-geo-selected');
        }
    });
    const tip = _geoTooltip();
    svgEl.addEventListener('mousemove', e => {
        const p = e.target.closest('path.tm-geo-active');
        if (!p) { tip.style.display = 'none'; return; }
        const cc = p.getAttribute('data-cc');
        const d  = countryData[cc] || {};
        tip.innerHTML = `${_flagEmoji(cc)} ${_esc(d.name || p.getAttribute('data-name') || cc)} <span style="color:var(--muted);margin-inline-start:4px">${Number(d.count) || 0}</span>`;
        tip.style.display = 'block';
        tip.style.left = (e.clientX + 12) + 'px';
        tip.style.top  = (e.clientY + 12) + 'px';
    });
    svgEl.addEventListener('mouseleave', () => { tip.style.display = 'none'; });
    if (onCountryClick) {
        svgEl.addEventListener('click', e => {
            const p = e.target.closest('path.tm-geo-active');
            if (p) onCountryClick(p.getAttribute('data-cc'));
        });
    }
}

function _geoPanelHtml(panelId, countryData, activeCC, onClearAttr) {
    const entries = Object.entries(countryData).sort((a, b) => b[1].count - a[1].count);
    if (!entries.length) return '';
    const max = entries[0][1].count || 1;
    const total = entries.reduce((n, [, d]) => n + d.count, 0) || 1;
    const top = entries.slice(0, 8).map(([cc, d]) => {
        const sel = activeCC === cc;
        const pct = (d.count / total * 100).toFixed(1);
        return `<div class="lg-row${sel ? ' lg-row-on' : ''}" role="button" tabindex="0" onclick="${panelId}_click(${_jsArg(cc)})" title="${thn('{name} - {count} request, {pct}%', '{name} - {count} requests, {pct}%', d.count, { name: d.name, count: d.count.toLocaleString(), pct })}">
            <span class="lg-id"><span class="lg-g">${_flagEmoji(cc)}</span><span class="lg-name">${_esc(d.name)}</span></span>
            <span class="lg-bad"></span>
            <span class="lg-n">${tmDigits(d.count.toLocaleString())}</span>
            <span class="lg-pct">${tmDigits(pct)}%</span>
        </div>`;
    }).join('');
    const clear = activeCC
        ? `<button type="button" class="sig-explore" onclick="${onClearAttr}" title="${th('Clear the country filter')}">${_flagEmoji(activeCC)} ${_esc((countryData[activeCC] || {}).name || activeCC)} <i class="ph-bold ph-x"></i></button>`
        : '';
    const more = entries.length > 8 ? `<div class="lg-tail">${thn('+{count} more country', '+{count} more countries', entries.length - 8, { count: tmNumber(entries.length - 8) })}</div>` : '';
    return `<div class="sig-root">
        <section class="sig-ep lg-geo">
            <div class="sig-ep-head">
                <i class="ph-fill ph-globe-hemisphere-west sig-ep-headic"></i>
                <span class="sc-sec-label">${thc('heading', 'Geography')}</span><span class="d-n">${tmDigits(entries.length)}</span>
                <span class="sc-sec-rule"></span>
                ${clear || `<span class="sig-ep-tot">${thn('{count} country', '{count} countries', entries.length, { count: entries.length.toLocaleString() })}</span>`}
            </div>
            <div class="tm-geo-grid">
                <div id="${panelId}Map" class="tm-geo-map"></div>
                <div class="lg-geo-side">
                    <div class="lg-rows">${top}</div>
                    ${more}
                </div>
            </div>
        </section>
    </div>`;
}

function classifyIp(ip) {
    if (!ip) return 'unknown';
    ip = ip.trim();
    const v4 = ip.match(/^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/);
    if (v4) {
        const o = v4.slice(1).map(Number);
        if (o.some(n => n > 255)) return 'unknown';
        const [a, b] = o;
        if (a === 127) return 'loopback';
        if (a === 169 && b === 254) return 'link-local';
        if (a === 10) return 'private';
        if (a === 172 && b >= 16 && b <= 31) return 'private';
        if (a === 192 && b === 168) return 'private';
        if (a === 100 && b >= 64 && b <= 127) return 'cgnat';
        return 'public';
    }
    let v6 = ip.replace(/^\[|\]$/g, '').split('%')[0].toLowerCase();
    if (!v6.includes(':')) return 'unknown';
    if (v6 === '::1') return 'loopback';
    if (v6.startsWith('fe80')) return 'link-local';
    if (v6.startsWith('fc') || v6.startsWith('fd')) return 'private';
    if (v6.startsWith('::ffff:') && v6.slice(7).includes('.')) return classifyIp(v6.slice(7));
    return 'public';
}

const _IP_CLASS_META = {
    'public':     [tc('ip', 'Public'), 'ip-badge-public'],
    'private':    [tc('ip', 'Private'), 'ip-badge-private'],
    'cgnat':      ['CGNAT', 'ip-badge-cgnat'],
    'loopback':   [tc('ip', 'Loopback'), 'ip-badge-muted'],
    'link-local': [tc('ip', 'Link-local'), 'ip-badge-muted'],
    'unknown':    ['?', 'ip-badge-muted'],
};

function ipClassBadge(cls) {
    const [label, klass] = _IP_CLASS_META[cls] || _IP_CLASS_META['unknown'];
    return `<span class="ip-badge ${klass}">${_esc(label)}</span>`;
}

function openIpDiagModal() {
    closeOtherPanels('ipDiagModal');
    const m = document.getElementById('ipDiagModal');
    if (!m) return;
    m.classList.add('open');
    document.getElementById('ipDiagBackdrop').classList.add('open');
    if (!setDetailDockOpen(true)) document.body.style.overflow = 'hidden';
    loadIpDiagnostic();
}

function closeIpDiagModal() {
    setDetailDockOpen(false);
    document.getElementById('ipDiagModal')?.classList.remove('open');
    document.getElementById('ipDiagBackdrop')?.classList.remove('open');
    document.body.style.overflow = '';
}

async function loadIpDiagnostic() {
    const body = document.getElementById('ipDiagBody');
    if (!body) return;
    body.innerHTML = `<div class="text-xs py-4 text-center" style="color:var(--muted)">${thc('label', 'Loading…')}</div>`;
    let d;
    try {
        d = await fetch('/api/diagnostics/client-ip').then(r => r.json());
    } catch (_) {
        body.innerHTML = `<div class="text-xs py-4 text-center" style="color:var(--red)">${th('Failed to load diagnostic.')}</div>`;
        return;
    }
    const row = (label, ip, cls, hint) => `
        <div style="border-bottom:1px solid var(--border);padding:8px 0">
            <div class="flex items-center gap-2">
                <span class="text-xs" style="color:var(--muted);min-width:120px">${_esc(label)}</span>
                <span class="text-xs font-mono truncate" style="color:var(--text);flex:1;min-width:0" title="${_esc(ip || '')}">${ip ? _esc(ip) : '<span style="color:var(--muted)">-</span>'}</span>
                ${ip ? ipClassBadge(cls || classifyIp(ip)) : ''}
            </div>
            ${hint ? `<div class="text-xs" style="color:var(--muted);margin-top:5px;padding-inline-start:128px">${_esc(hint)}</div>` : ''}
        </div>`;

    const hdrRows = Object.entries(d.headers || {}).map(([k, v]) => `
        <div class="flex items-center gap-2 py-1.5" style="border-bottom:1px solid var(--border)">
            <span class="text-xs font-mono" style="color:var(--muted);min-width:120px">${_esc(k)}</span>
            <span class="text-xs font-mono truncate" style="color:${v ? 'var(--text)' : 'var(--muted)'};flex:1;min-width:0" title="${_esc(v || '')}">${v ? _esc(v) : th('not set')}</span>
        </div>`).join('');

    const spoofable = d.effective_class === 'private' || d.effective_class === 'loopback' || d.effective_class === 'cgnat';

    body.innerHTML = `
        <div class="rounded-xl p-3 mb-3" style="background:var(--card);border:1px solid var(--border)">
            ${row(t('App sees (client)'), d.effective_ip, d.effective_class)}
            ${row(t('Socket peer'), d.socket_peer, d.socket_peer_class, t('The direct TCP connection - your reverse proxy, or the real client if none.'))}
            <div class="flex items-center gap-2 py-2" style="border-bottom:1px solid var(--border)">
                <span class="text-xs" style="color:var(--muted);min-width:120px">${th('Proxy trusted')}</span>
                <span class="text-xs font-mono" style="color:var(--text)">${d.proxy_trusted === undefined ? '-' : d.proxy_trusted ? thc('label', 'Yes') : thc('label', 'No')}</span>
            </div>
            <div class="flex items-center gap-2 py-2">
                <span class="text-xs" style="color:var(--muted);min-width:120px">${th('Trusted hops')}</span>
                <span class="text-xs font-mono" style="color:var(--text)">${_esc(d.proxy_hops)}</span>
            </div>
        </div>
        <div class="text-xs font-semibold uppercase tracking-wide mb-2" style="color:var(--muted)">${th('Forwarding Headers')}</div>
        <div class="rounded-xl p-3 mb-3" style="background:var(--card);border:1px solid var(--border)">
            ${hdrRows}
        </div>
        ${d.proxy_trusted === false && ((d.headers || {})['X-Forwarded-For'] || (d.headers || {})['X-Forwarded-Proto'] || (d.headers || {})['X-Forwarded-Host']) ? `<div class="rounded-xl p-3 mb-3 text-xs" style="background:rgba(210,153,34,0.1);border:1px solid rgba(210,153,34,0.3);color:var(--text)"><i class="ph-bold ph-warning" style="color:var(--yellow);margin-inline-end:6px"></i>${th('Forwarding headers arrived from {strong}, which is not in {trusted_proxies}, so they were ignored. If that address is your reverse proxy, add it to {trusted_proxies2}.', { strong: tmHtml(`<strong>${_esc(d.socket_peer || '')}</strong>`), trusted_proxies: tmHtml(`<code class="font-mono">TRUSTED_PROXIES</code>`), trusted_proxies2: tmHtml(`<code class="font-mono">TRUSTED_PROXIES</code>`) })}</div>` : ''}
        ${spoofable ? `<div class="rounded-xl p-3 text-xs" style="background:rgba(210,153,34,0.1);border:1px solid rgba(210,153,34,0.3);color:var(--text)"><i class="ph-bold ph-warning" style="color:var(--yellow);margin-inline-end:6px"></i>${th('The client IP the app trusts is {strong}. If clients should reach you from the public internet, a proxy in front is rewriting it - check that your trusted hops and the upstream {trustedips} are set correctly, or real client IPs will be lost to logs, CrowdSec and ipAllowList.', { strong: tmHtml(`<strong>${_esc(d.effective_class)}</strong>`), trustedips: tmHtml(`<code class="font-mono">trustedIPs</code>`) })}</div>` : ''}`;
}

function _initMobileFilterBars() {
    if (window.innerWidth > 640) return;
    document.querySelectorAll('.filter-bar:not([data-fb-init])').forEach(bar => {
        bar.dataset.fbInit = '1';
        const searchBtn = document.createElement('button');
        searchBtn.className = 'fb-search-icon';
        searchBtn.title = tc('tooltip', 'Search');
        searchBtn.innerHTML = '<i class="ph-bold ph-magnifying-glass" style="font-size:13px"></i>';
        searchBtn.onclick = () => {
            bar.classList.add('fb-open');
            bar.querySelector('input[type=text],input[type=search]')?.focus();
        };
        const cancelBtn = document.createElement('button');
        cancelBtn.className = 'fb-cancel-icon';
        cancelBtn.title = tc('tooltip', 'Cancel');
        cancelBtn.innerHTML = '<i class="ph-bold ph-arrow-left" style="font-size:13px"></i>';
        cancelBtn.onclick = () => {
            bar.classList.remove('fb-open');
            const inp = bar.querySelector('input[type=text],input[type=search]');
            if (inp) { inp.value = ''; inp.dispatchEvent(new Event('input')); }
        };
        bar.insertBefore(cancelBtn, bar.firstChild);
        bar.insertBefore(searchBtn, bar.firstChild);
        if (bar.querySelector('.fb-secondary')) {
            const filterBtn = document.createElement('button');
            filterBtn.className = 'fb-filter-icon';
            filterBtn.title = t('More filters');
            filterBtn.innerHTML = '<i class="ph-bold ph-sliders" style="font-size:13px"></i>';
            filterBtn.onclick = () => {
                const open = bar.classList.toggle('fb-filter-open');
                filterBtn.classList.toggle('active', open);
            };
            bar.appendChild(filterBtn);
        }
    });
}

let _notifData       = [];
let _notifReadUntil  = parseInt(localStorage.getItem('notifReadUntil') || '0', 10);
let _notifPanelOpen  = false;

const _NOTIF_ICONS = {
    success: 'ph-check-circle',
    warning: 'ph-warning',
    error:   'ph-x-circle',
    info:    'ph-info',
};

function _notifRelTime(ts) {
    const diff = Math.floor((Date.now() - new Date(ts).getTime()) / 1000);
    if (diff < 60)  return t('just now');
    if (diff < 3600) return t('{floor}m ago', { floor: Math.floor(diff / 60) });
    if (diff < 86400) return t('{floor}h ago', { floor: Math.floor(diff / 3600) });
    return t('{floor}d ago', { floor: Math.floor(diff / 86400) });
}

async function fetchNotifications() {
    try {
        const res  = await fetch('/api/notifications');
        if (!res.ok) return;
        _notifData = await res.json();
        try {
            const st = await (await fetch('/api/notifications/state')).json();
            if (typeof st.read_until === 'number') {
                _notifReadUntil = st.read_until;
                localStorage.setItem('notifReadUntil', _notifReadUntil);
            }
        } catch (e) {}
        _renderNotifPanel();
        _syncBrowserNotifs();
    } catch(e) {}
}

const NOTIF_CATEGORY_LABELS = {
    config: t('Config'), backup: t('Backups'), security: t('Security'), traefik: 'Traefik',
    certs: t('Certificates'), crowdsec: 'CrowdSec', agent: t('Agents'), update: t('Updates'),
};

const _tabIcon = id => (TAB_DEFS.find(t => t.id === id) || {}).icon;

const NOTIF_CATEGORY_ICONS = {
    config:   _tabIcon('static'),
    backup:   'ph-archive-box',
    security: 'ph-lock-simple',
    traefik:  'ph-signpost',
    certs:    _tabIcon('certs'),
    crowdsec: _tabIcon('crowdsec'),
    agent:    'ph-robot',
    update:   'ph-arrow-circle-up',
};

let _notifCatFilter = '';

function setNotifCategory(cat, ev) {
    if (ev) ev.stopPropagation();
    _notifCatFilter = _notifCatFilter === cat ? '' : cat;
    _renderNotifPanel();
}

function _renderNotifFilters() {
    const row = document.getElementById('notifFilters');
    if (!row) return;
    const order = Object.keys(NOTIF_CATEGORY_LABELS);
    const present = [];
    for (const n of _notifData) {
        const c = n.category || 'config';
        if (!present.includes(c)) present.push(c);
    }
    if (present.length < 2) {
        row.style.display = 'none'; row.innerHTML = ''; _notifCatFilter = '';
        return;
    }
    if (_notifCatFilter && !present.includes(_notifCatFilter)) _notifCatFilter = '';
    present.sort((a, b) => order.indexOf(a) - order.indexOf(b));
    row.style.display = '';
    const chip = (cat, label, icon, count) => {
        const on = _notifCatFilter === cat;
        return `<button class="notif-cat-chip${on ? ' active' : ''}" onclick="setNotifCategory(${_jsArg(cat)}, event)"`
             + ` title="${_esc(label)} (${count})" aria-label="${_esc(label)}"><i class="ph-bold ${icon}"></i></button>`;
    };
    row.innerHTML = chip('', tc('filter', 'All'), 'ph-stack', _notifData.length)
        + present.map(c => chip(c, NOTIF_CATEGORY_LABELS[c] || c,
                                NOTIF_CATEGORY_ICONS[c] || 'ph-circle',
                                _notifData.filter(x => (x.category || 'config') === c).length)).join('');
}

function _renderNotifPanel() {
    const list  = document.getElementById('notifList');
    const badge = document.getElementById('notifBadge');
    const markReadBtn = document.getElementById('notifMarkRead');
    if (!list || !badge) return;

    const shown = _notifCatFilter
        ? _notifData.filter(n => (n.category || 'config') === _notifCatFilter)
        : _notifData;
    _renderNotifFilters();

    const unreadCount = _notifData.filter(n => (n.id || 0) > _notifReadUntil).length;
    const hasUnread = unreadCount > 0;

    badge.classList.toggle('hidden', !hasUnread);

    if (markReadBtn) markReadBtn.style.display = hasUnread ? '' : 'none';

    const clearAllBtn = document.getElementById('notifClearAll');
    if (clearAllBtn) clearAllBtn.style.display = _notifData.length ? '' : 'none';

    if (!_notifData.length) {
        list.innerHTML = `<div class="notif-empty"><i class="ph-light ph-bell-slash" style="font-size:32px;opacity:0.3;display:block;margin-bottom:8px"></i>${th('No notifications yet')}</div>`;
        return;
    }

    if (!shown.length) {
        const label = NOTIF_CATEGORY_LABELS[_notifCatFilter] || _notifCatFilter;
        list.innerHTML = `<div class="notif-empty"><i class="ph-light ph-funnel" style="font-size:32px;opacity:0.3;display:block;margin-bottom:8px"></i>${th('Nothing in {label}', { label })}</div>`;
        return;
    }

    list.innerHTML = shown.map((n, i) => {
        const isUnread = (n.id || 0) > _notifReadUntil;
        const type  = n.type || 'info';
        const icon  = _NOTIF_ICONS[type] || 'ph-info';
        return `<div class="notif-item${isUnread ? ' unread' : ''}">
            <div class="notif-icon ${_esc(type)}"><i class="ph-bold ${icon}"></i></div>
            <div class="notif-body">
                <div class="notif-msg">${_esc(n.msg)}</div>
                <div class="notif-ts">${_esc(_notifRelTime(n.ts))}<span class="notif-cat">${_esc(NOTIF_CATEGORY_LABELS[n.category] || n.category || t('Config'))}</span></div>
            </div>
            <button class="notif-delete-btn" onclick="deleteNotification(${_jsArg(n.ts)}, ${Number(n.id) || 0})" title="${thc('tooltip', 'Dismiss')}"><i class="ph-bold ph-x"></i></button>
        </div>`;
    }).join('');
}

function toggleNotifPanel() {
    const panel = document.getElementById('notifPanel');
    const btn   = document.getElementById('notifBellBtn');
    if (!panel) return;
    _notifPanelOpen = !_notifPanelOpen;
    panel.classList.toggle('open', _notifPanelOpen);
    const color = _notifPanelOpen ? 'var(--accent)' : '';
    if (btn)  btn.style.color  = color;
    if (_notifPanelOpen) {
        if (btn) {
            const r = btn.getBoundingClientRect();
            const panelW = Math.min(360, window.innerWidth - 16);
            panel.style.position = 'fixed';
            panel.style.top  = (r.bottom + 8) + 'px';
            panel.style.left = _panelLeftUnder(r, panelW) + 'px';
            panel.style.right = 'auto';
            panel.style.width = panelW + 'px';
        }
    } else {
        markNotifsRead();
    }
}

async function markNotifsRead() {
    _notifReadUntil = Math.max(_notifReadUntil, ..._notifData.map(n => n.id || 0), 0);
    localStorage.setItem('notifReadUntil', _notifReadUntil);
    _renderNotifPanel();
    try {
        await fetch('/api/notifications/read', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
            body: JSON.stringify({ all: true }),
        });
    } catch (e) {}
}

async function deleteNotification(ts, id) {
    try {
        await fetch('/api/notifications/delete', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
            body: JSON.stringify(id ? { id } : { ts })
        });
        await fetchNotifications();
        _renderNotifPanel();
    } catch(e) {}
}

async function clearAllNotifications() {
    try {
        await fetch('/api/notifications/clear', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json', ..._csrfHeaders() },
            body: JSON.stringify({})
        });
        await fetchNotifications();
    } catch(e) {}
}

const BROWSER_NOTIF_KEY     = 'tmBrowserNotifs';
const BROWSER_NOTIF_SEV_KEY = 'tmBrowserNotifsSeverity';
const BROWSER_NOTIF_SEVERITIES = ['all', 'warning'];
const BROWSER_NOTIF_BURST = 3;

const _BROWSER_NOTIF_TITLES = {
    success: 'Traefik Manager',
    info:    'Traefik Manager',
    warning: t('Traefik Manager: warning'),
    error:   t('Traefik Manager: error'),
};

const _BROWSER_NOTIF_RANK = { info: 0, success: 0, warning: 1, error: 2 };

let _notifSeenTs = null;

function browserNotifSupport() {
    if (window.isSecureContext === false) return { ok: false, reason: 'insecure' };
    if (typeof Notification === 'undefined') return { ok: false, reason: 'unsupported' };
    return { ok: true, reason: '' };
}

function browserNotifsEnabled() {
    return localStorage.getItem(BROWSER_NOTIF_KEY) === '1';
}

function browserNotifsActive() {
    return browserNotifsEnabled() && browserNotifSupport().ok && Notification.permission === 'granted';
}

function browserNotifSeverity() {
    const v = localStorage.getItem(BROWSER_NOTIF_SEV_KEY);
    return BROWSER_NOTIF_SEVERITIES.includes(v) ? v : 'all';
}

function setBrowserNotifSeverity(sev) {
    if (!BROWSER_NOTIF_SEVERITIES.includes(sev)) return;
    localStorage.setItem(BROWSER_NOTIF_SEV_KEY, sev);
}

function _requestNotifPermission() {
    return new Promise(resolve => {
        let settled = false;
        const finish = perm => {
            if (settled) return;
            settled = true;
            resolve(perm || Notification.permission);
        };
        try {
            const ret = Notification.requestPermission(finish);
            if (ret && typeof ret.then === 'function') ret.then(finish).catch(() => finish(Notification.permission));
        } catch(e) {
            finish(Notification.permission);
        }
    });
}

async function enableBrowserNotifs() {
    const support = browserNotifSupport();
    if (!support.ok) return support;
    let perm = Notification.permission;
    if (perm === 'default') perm = await _requestNotifPermission();
    if (perm !== 'granted') {
        localStorage.setItem(BROWSER_NOTIF_KEY, '0');
        return { ok: false, reason: 'denied' };
    }
    localStorage.setItem(BROWSER_NOTIF_KEY, '1');
    _notifSeenTs = new Set(_notifData.map(n => n.ts));
    return { ok: true, reason: '' };
}

function disableBrowserNotifs() {
    localStorage.setItem(BROWSER_NOTIF_KEY, '0');
}

function _browserNotifWanted(type) {
    if (browserNotifSeverity() !== 'warning') return true;
    return (_BROWSER_NOTIF_RANK[type] || 0) >= 1;
}

function _showBrowserNotif(type, body, tag) {
    try {
        const notif = new Notification(_BROWSER_NOTIF_TITLES[type] || _BROWSER_NOTIF_TITLES.info, {
            body: body,
            tag:  'tm-' + tag,
            icon: tmUrl('/static/icons/icon-192x192.png'),
        });
        notif.onclick = () => {
            window.focus();
            try { notif.close(); } catch(e) {}
            if (!_notifPanelOpen) toggleNotifPanel();
        };
    } catch(e) {}
}

function _syncBrowserNotifs() {
    const seen = _notifSeenTs;
    _notifSeenTs = new Set(_notifData.map(n => n.ts));
    if (!browserNotifsEnabled()) return;
    if (!browserNotifSupport().ok) return;
    if (Notification.permission !== 'granted') {
        disableBrowserNotifs();
        if (typeof renderBrowserNotifs === 'function') renderBrowserNotifs();
        showToast(t('Desktop notifications are blocked by this browser, so they have been turned off'), 'error', false);
        return;
    }
    if (seen === null) return;
    const fresh = _notifData.filter(n => !seen.has(n.ts) && _browserNotifWanted(n.type || 'info'));
    if (!fresh.length) return;
    if (fresh.length > BROWSER_NOTIF_BURST) {
        _showBrowserNotif('info', tn('{n} new notification', '{n} new notifications', fresh.length), 'burst');
        return;
    }
    fresh.slice().reverse().forEach(n => _showBrowserNotif(n.type || 'info', n.msg || '', n.ts));
}

let _navReflowPending = false;

const NAV_PHONE_BELOW = 768;

function _navItems(bar, menu) {
    return [...bar.children, ...menu.children]
        .filter(el => el.dataset && el.dataset.navprio)
        .map(el => ({ el, prio: parseInt(el.dataset.navprio, 10) }))
        .sort((a, b) => a.prio - b.prio);
}

function _navMovable(el) {
    if (el.id !== 'serverSwitcherWrap') return true;
    return window.innerWidth < NAV_PHONE_BELOW;
}

function _navRestore(bar, menu, wrap) {
    [...bar.children, ...menu.children]
        .filter(el => el.dataset && el.dataset.navorder !== undefined)
        .sort((a, b) => a.dataset.navorder - b.dataset.navorder)
        .forEach(el => bar.insertBefore(el, wrap));
}

function _navVisible(el) {
    if (el.classList.contains('hidden') || el.style.display === 'none') return false;
    return getComputedStyle(el).display !== 'none';
}

const NAV_CAP_BELOW = 1440;

const NAV_PINNED = ['navAddRouteBtn', 'navAddMwBtn', 'customizeBtn'];

const NAV_NARROW_MAX = 5;

function reflowNav() {
    const bar = document.getElementById('navActions');
    const wrap = document.getElementById('navMoreWrap');
    const menu = document.getElementById('navMoreMenu');
    if (!bar || !wrap || !menu || getComputedStyle(bar).display === 'none') return;

    const items = _navItems(bar, menu);
    const phone  = window.innerWidth < NAV_PHONE_BELOW;
    const narrow = !phone && window.innerWidth < NAV_CAP_BELOW;

    _navRestore(bar, menu, wrap);

    if (phone) {
        wrap.style.display = '';
        for (const { el } of items) {
            if (_navMovable(el) && el.id !== 'customizeBtn') menu.appendChild(el);
        }
    } else if (narrow) {
        wrap.style.display = '';
        const pinnedCount = items.filter(({ el }) => NAV_PINNED.includes(el.id) && _navVisible(el)).length;
        let slots = Math.max(0, NAV_NARROW_MAX - 1 - pinnedCount);
        for (const { el } of [...items].reverse()) {
            if (NAV_PINNED.includes(el.id)) continue;
            if (!_navMovable(el)) continue;
            if (_navVisible(el) && slots > 0) { slots--; continue; }
            menu.appendChild(el);
        }
    } else {
        wrap.style.display = 'none';
        const room = () => bar.parentElement.clientWidth - bar.parentElement.firstElementChild.offsetWidth - 24;
        if (bar.offsetWidth > room()) wrap.style.display = '';

        for (const { el } of items) {
            if (bar.offsetWidth <= room()) break;
            if (!_navVisible(el) || !_navMovable(el)) continue;
            menu.appendChild(el);
        }
    }

    const moved = [...menu.children].filter(_navVisible).length;
    wrap.style.display = moved ? '' : 'none';
    if (!moved) closeNavMore();
    _navReflowPending = false;
}

function scheduleNavReflow() {
    if (_navReflowPending) return;
    _navReflowPending = true;
    requestAnimationFrame(reflowNav);
}

function toggleNavMore() {
    document.getElementById('navMoreMenu')?.classList.toggle('open');
}

function closeNavMore() {
    document.getElementById('navMoreMenu')?.classList.remove('open');
}

function initNavOverflow() {
    const bar = document.getElementById('navActions');
    if (!bar) return;
    [...bar.children].forEach((el, i) => { el.dataset.navorder = i; });
    scheduleNavReflow();
    window.addEventListener('resize', scheduleNavReflow);
    document.addEventListener('click', e => {
        if (!e.target.closest('#navMoreWrap')) closeNavMore();
    });
    const menu = document.getElementById('navMoreMenu');
    new MutationObserver(muts => {
        if (muts.every(m => m.target === menu)) return;
        scheduleNavReflow();
    }).observe(document.getElementById('navActions').parentElement, {
        attributes: true, attributeFilter: ['class', 'style'], subtree: true,
    });
}

function toggleSideNavDrawer() {
    const open = document.documentElement.classList.toggle('tm-drawer-open');
    document.body.style.overflow = open ? 'hidden' : '';
}

function closeSideNavDrawer() {
    document.documentElement.classList.remove('tm-drawer-open');
    document.body.style.overflow = '';
}

async function _traefikVersionParts() {
    const server = (typeof _activeAgent !== 'undefined' && _activeAgent) ? _activeAgent.id : '';
    const data = await agentFetch('/api/traefik/version').then(r => (r.ok ? r.json() : null)).catch(() => null);
    const now = (typeof _activeAgent !== 'undefined' && _activeAgent) ? _activeAgent.id : '';
    if (server !== now) return null;
    const m = String((data && data.Version) || '').match(/(\d+)\.(\d+)\.(\d+)/);
    return m ? [+m[1], +m[2], +m[3]] : null;
}

function _atLeast38(parts) {
    return !!parts && (parts[0] > 3 || (parts[0] === 3 && parts[1] >= 8));
}

function _atLeast37(parts) {
    return !!parts && (parts[0] > 3 || (parts[0] === 3 && parts[1] >= 7));
}

function _hasTransportTls(parts) {
    if (!parts) return false;
    const [major, minor, patch] = parts;
    if (major !== 3) return major > 3;
    return minor > 8 || (minor === 8 && patch >= 2) || (minor === 7 && patch >= 22);
}

let _pqSupport = null;

function _pqServer() {
    return (typeof _activeAgent !== 'undefined' && _activeAgent) ? String(_activeAgent.id) : '';
}

function pqSupport() {
    return _pqSupport && _pqSupport.server === _pqServer() ? _pqSupport : null;
}

async function pqLoad() {
    const server = _pqServer();
    const data = await fetch('/api/traefik/curves' + (server ? '?server=' + encodeURIComponent(server) : ''))
        .then(r => (r.ok ? r.json() : null)).catch(() => null);
    if (server !== _pqServer()) return;
    const known = !!(data && data.known && Array.isArray(data.accepted) && Array.isArray(data.strict));
    _pqSupport = { ...(known ? data : { version: '', accepted: [], strict: [], classic: [] }), known, server };
    pqRefreshAll();
}

function _pqNames(curves) {
    return (Array.isArray(curves) ? curves : String(curves || '').split(/[\s,]+/)).map(String).filter(Boolean);
}

function pqNotAccepted(curves) {
    const s = pqSupport();
    if (!s || !s.known || s.newer) return [];
    const ok = new Set([...s.classic, ...s.accepted, ...s.accepted.map(c => c.toLowerCase())]);
    return _pqNames(curves).filter(c => !ok.has(c));
}

function saveWarnings(json) {
    (json && Array.isArray(json.warnings) ? json.warnings : []).forEach(w => showToast(String(w), 'warning'));
}

function tlsCurveIsPq(curve) {
    return /mlkem/i.test(String(curve || ''));
}

function pqShare(rows) {
    let pq = 0, classic = 0;
    (rows || []).forEach(e => {
        const c = e && e.tlsCurve;
        if (!c) return;
        if (tlsCurveIsPq(c)) pq++;
        else classic++;
    });
    return pqShareOf({ pq, classic });
}

function pqShareOf(counts) {
    const n = key => Math.max(0, Number(counts && counts[key]) || 0);
    const pq = n('pq'), classic = n('classic'), other = n('other'), without = n('without');
    const tls = pq + classic + other;
    return { tls, pq, classic, other, without, pct: pctOf(pq, tls), text: tls ? pctText(pq, tls) : '' };
}

function pctOf(n, total) {
    if (!total) return null;
    return n === total ? 100 : Math.min(99, Math.round((n / total) * 100));
}

function pctLessThanOne(n, total) {
    return n > 0 && n / total < 0.01;
}

function pctText(n, total) {
    return pctLessThanOne(n, total) ? t('less than 1%') : tmDigits(pctOf(n, total)) + '%';
}

function pctShort(n, total) {
    return pctLessThanOne(n, total) ? '<1' : String(pctOf(n, total) || 0);
}

const PQ_LOG_TTL = 60000;
const _pqLog = new Map();

function pqLogged(lines) {
    const kept = _pqLog.get(_pqServer() + '|' + (lines || 0));
    return kept ? kept.data : null;
}

function pqLogGone(lines) {
    const kept = _pqLog.get(_pqServer() + '|' + (lines || 0));
    return !!(kept && kept.gone);
}

async function pqLogLoad(lines, again) {
    const key = _pqServer() + '|' + (lines || 0);
    const kept = _pqLog.get(key) || { at: 0, data: null, wait: null };
    if (kept.wait) return kept.wait;
    if (!again && Date.now() - kept.at < PQ_LOG_TTL) return kept.data;
    _pqLog.set(key, kept);
    kept.wait = agentFetch('/api/logs/pq' + (lines ? '?lines=' + lines : ''))
        .then(async r => {
            const d = await r.json();
            kept.gone = !r.ok && d.code === 'agent_unreachable';
            if (kept.gone) kept.data = null;
            if (r.ok && d.ok && Array.isArray(d.routers) && Array.isArray(d.curves)) kept.data = d;
        })
        .catch(() => {})
        .then(() => { kept.at = Date.now(); kept.wait = null; return kept.data; });
    return kept.wait;
}

function pqPeriod(d) {
    const seen = (Number(d.lines) || 0) + (Number(d.broken) || 0);
    if (d.source === 'lines' || !d.from) return tn('last {n} log line', 'last {n} log lines', seen, { n: tmNumber(seen) });
    return t('since {date}', { date: tmDate(d.from, { dateStyle: 'medium', timeStyle: 'short' }) });
}

function pqPeriodTip(d) {
    const seen = (Number(d.lines) || 0) + (Number(d.broken) || 0);
    const read = tn('{n} line of the access log was read.', '{n} lines of the access log were read.', seen, { n: tmNumber(seen) });
    if (d.source === 'lines') return read + ' ' + t('This agent is older and cannot count its whole log.');
    return d.whole ? read + ' ' + t('Rotated files are not counted.') : read + ' ' + t('Older lines were not read.');
}

function pqReasonShort(d) {
    switch (d && d.reason) {
        case 'no_path': return t('no access log was found');
        case 'unreadable': return t('the access log cannot be read');
        case 'not_json': return t('the access log is not JSON');
        case 'too_old': return t('Traefik {version} does not log it', { version: String(d.version || '') });
        case 'no_field': return t('the log lines do not carry it');
    }
    return t('no TLS request in this period');
}

const PQ_FEW = 20;

const PQ_SUMS = ['pq', 'classic', 'other', 'without', 'conflicted'];

function pqSum(rows) {
    const sum = Object.fromEntries(PQ_SUMS.map(k => [k, 0]));
    rows.forEach(r => PQ_SUMS.forEach(k => { sum[k] += Number(r[k]) || 0; }));
    return sum;
}

function pqRowName(row, pool) {
    const name = String(row.router || ''), entryPoint = String(row.entryPoint || '');
    if (!entryPoint || !name.startsWith(entryPoint + '-') || findItems({ name, protocol: 'http' }, pool).length) return name;
    return name.slice(entryPoint.length + 1);
}

function pqOfRoute(d, app, pool = routePool()) {
    const own = String(app.liveName || app.name || '');
    const ref = { name: own.includes('@') ? own : own + '@' + (app.provider || 'file') };
    const named = d.routers.map(row => ({ name: pqRowName(row, pool), row }));
    const rows = findItems(ref, named).map(x => x.row);
    return { counts: pqSum(rows), twins: findItems({ ...ref, protocol: 'http', enabled: true }, pool).length > 1 };
}

function pqOfEntryPoint(d, name) {
    return { counts: pqSum(d.routers.filter(r => r.entryPoint === name)), twins: false };
}

function pqSeen(d, found) {
    const s = pqShareOf(found.counts), rest = pqShareOf(d.rest || {});
    const unknown = (why, long) => ({ state: 'unknown', label: t('Seen in traffic: unknown'), why, long: long || '', notes: [] });
    if (found.twins) return unknown(t('several routes have this name'), t('Several routes have this name and provider. The log cannot tell them apart.'));
    if (!s.tls) {
        if (s.without) return unknown(d.reason === 'too_old' ? pqReasonShort(d) : t('the log lines do not carry it'));
        if (d.known && rest.tls + rest.without) return unknown(t('the log names too many routers'), t('The log names more routers than are counted one by one.'));
        return unknown(d.known ? t('no TLS request in this period') : pqReasonShort(d));
    }
    const notes = [];
    if (s.without) notes.push(tn('{n} more request without a logged key exchange', '{n} more requests without a logged key exchange', s.without, { n: tmNumber(s.without) }));
    if (s.other) notes.push(tn('{n} request with a key exchange Traefik Manager does not know', '{n} requests with a key exchange Traefik Manager does not know', s.other, { n: tmNumber(s.other) }));
    if (s.other === s.tls) return { ...unknown(t('key exchange not recognized')), share: s, notes };
    const [state, label] = s.pq === s.tls ? ['pq', t('Seen in traffic: post-quantum')]
        : s.classic === s.tls ? ['classic', t('Seen in traffic: no post-quantum')]
        : ['mixed', t('Seen in traffic: {share} post-quantum', { share: s.text })];
    return { state, label, why: '', long: '', share: s, notes, conflicted: found.counts.conflicted };
}

function pqSeenBadge(seen) {
    const meter = seen.state === 'unknown' ? '<i class="ph-bold ph-question" aria-hidden="true"></i>'
        : `<span class="pq-meter" aria-hidden="true"><i style="width:${Number(seen.share.pct) || 0}%"></i></span>`;
    return `<span class="pq-seen pq-seen-${_esc(seen.state)}">${meter}${_esc(seen.label)}</span>`;
}

function pqSeenCount(d, seen) {
    const n = seen.share ? seen.share.tls : 0;
    return [tn('{n} TLS request', '{n} TLS requests', n, { n: tmNumber(n) }), pqPeriod(d), n < PQ_FEW ? t('few requests so far') : ''].filter(Boolean).join(' \u00b7 ');
}

function pqOtherTip(d) {
    const names = d.curves.filter(c => c && !c.known).map(c => String(c.name));
    return t('Traefik Manager does not know these key exchanges, so they count as neither: {names}', { names: tmList(names) });
}

function pqReason(d) {
    const curve = tmHtml('<code>TLSCurve</code>');
    switch (d && d.reason) {
        case 'no_path': return th('The access log cannot be found. Check its path in the settings.');
        case 'unreadable': return th('The access log cannot be read. Check its permissions.');
        case 'not_json': return th('Only the JSON access log records the key exchange. Set {accesslog_format_json} in the static config.', { accesslog_format_json: tmHtml('<code>accessLog.format: json</code>') });
        case 'too_old': return th('Traefik {version} does not log the key exchange. Traefik 3.7.23, 3.8.3 and newer do.', { version: String(d.version || '') });
        case 'no_field': return th('These lines carry no {tlscurve}. Either {accesslog_fields} leaves it out, or Traefik was too old when it wrote them.', { tlscurve: curve, accesslog_fields: tmHtml('<code>accessLog.fields</code>') });
        case 'no_requests': return th('No request in the access log yet.');
    }
    return th('No TLS request in this window.');
}

function pqClass(minVersion, curves) {
    const list = _pqNames(curves);
    if (!list.length) return 'default';
    if (pqNotAccepted(list).length) return 'refused';
    const pq = list.filter(tlsCurveIsPq).length;
    if (pq === list.length) return 'strict';
    return pq ? 'preferred' : 'classic';
}

function _pqDefaultText(s, version) {
    if (!s || !s.known) return t('Traefik picks the key exchanges. Its version is not known, so it is not known whether it offers post-quantum ones.');
    return s.default
        ? t('Traefik {version} picks the key exchanges and offers post-quantum ones by default.', { version })
        : t('Traefik {version} picks the key exchanges and offers no post-quantum ones by default.', { version });
}

function pqBadge(cls, extra, curves) {
    const s = pqSupport();
    const version = s && s.known ? String(s.version).replace(/^v/, '') : '';
    const def = {
        strict:    ['ph-shield-check', t('Post-quantum only'), t('Only TLS 1.3 with a post-quantum key exchange. Clients or backends without it are refused.')],
        preferred: ['ph-shield-plus', t('Post-quantum preferred'), t('Post-quantum key exchange first, classic curves still accepted.')],
        classic:   ['ph-shield-warning', t('Classic only'), s && s.known && s.warns
            ? t('No post-quantum key exchange. Traefik {version} logs a warning for it.', { version }) : t('No post-quantum key exchange.')],
        default:   ['ph-shield', t('Traefik default'), _pqDefaultText(s, version)],
        refused:   ['ph-warning', t('Not accepted'), t('Traefik {version} does not accept {names} as a curve preference. Everything that uses it stops answering.',
            { version, names: tmList(pqNotAccepted(curves)) })],
    }[cls] || null;
    if (!def) return '';
    return `<span class="${extra ? extra + ' pq-tone pq-tone-' + cls : 'tm-pq tm-pq-' + cls}" title="${_esc(def[2])}"><i class="ph-bold ${def[0]}"></i>${_esc(def[1])}</span>`;
}

function _pqNote(s) {
    if (!s) return '';
    if (!s.known) return t('The Traefik version of this server is not known, so "Post-quantum only" is not offered. A name Traefik does not accept stops everything that uses it.');
    const version = String(s.version).replace(/^v/, '');
    if (s.strict.length) return t('Post-quantum names Traefik {version} accepts: {names}', { version, names: tmList(s.accepted) });
    return s.default
        ? t('Traefik {version} accepts no post-quantum names here, so "Post-quantum only" is not offered. It already offers post-quantum key exchanges by default.', { version })
        : t('Traefik {version} has no post-quantum key exchanges, so the presets are not offered. A newer Traefik has them.', { version });
}

function _pqField(bar, key) {
    const id = bar.dataset[key];
    return id ? document.getElementById(id) : null;
}

function pqRefresh(bar) {
    if (!bar) return;
    if (!bar.dataset.pqReady) {
        bar.dataset.pqReady = '1';
        bar.innerHTML = `<span class="pq-bar-badge"></span>`
            + `<span class="pq-bar-btns"><button type="button" class="btn-secondary text-xs" onclick="pqPreset(this,'compatible')" title="${th('Remove curvePreferences so Traefik uses its defaults, which include post-quantum key exchanges. Every client still connects.')}"><i class="ph-bold ph-shield-plus"></i> ${th('Post-quantum (compatible)')}</button>`
            + `<button type="button" class="btn-secondary text-xs" onclick="pqPreset(this,'strict')" title="${th('TLS 1.3 and post-quantum key exchanges only. Refuses anything without them.')}"><i class="ph-bold ph-shield-check"></i> ${th('Post-quantum only')}</button></span>`
            + '<p class="pq-bar-note"></p>';
    }
    const min = _pqField(bar, 'pqMin');
    const curves = _pqField(bar, 'pqCurves');
    const badge = bar.querySelector('.pq-bar-badge');
    if (badge) badge.innerHTML = pqBadge(pqClass(min ? min.value : '', curves ? curves.value : ''), 'btn-secondary text-xs', curves ? curves.value : '');
    const off = !curves || curves.disabled;
    const s = pqSupport();
    bar.querySelectorAll('button').forEach((b, i) => {
        b.disabled = off || (i === 0 ? !!(s && s.known && !s.default) : !(s && s.known && s.strict.length));
    });
    const note = bar.querySelector('.pq-bar-note');
    if (note) note.textContent = _pqNote(s);
}

function pqRefreshAll(root) {
    const scope = root || (typeof document !== 'undefined' ? document : null);
    if (!scope || typeof scope.querySelectorAll !== 'function') return;
    scope.querySelectorAll('.pq-bar').forEach(pqRefresh);
}

function _pqTouch(el) {
    if (el) el.dispatchEvent(new Event(el.tagName === 'SELECT' ? 'change' : 'input', { bubbles: true }));
}

function _pqSetSelect(el, value) {
    if (!el || el.disabled) return;
    if (value && ![...el.options].some(o => o.value === value)) return;
    el.value = value;
    _pqTouch(el);
}

async function pqPreset(btn, kind) {
    const bar = btn && btn.closest('.pq-bar');
    if (!bar) return;
    const curves = _pqField(bar, 'pqCurves');
    if (!curves || curves.disabled) return;
    if (kind === 'strict') {
        const s = pqSupport();
        if (!s || !s.known || !s.strict.length) return;
        const msg = bar.dataset.pqWho === 'clients'
            ? t('Clients without TLS 1.3 or a post-quantum key exchange can no longer connect to routes using this profile. Older browsers and devices may be locked out.')
            : t('Backends without TLS 1.3 or a post-quantum key exchange are refused, so their routes stop working.');
        if (!await _confirm(msg, t('Post-quantum only'), t('Apply'))) return;
        _pqSetSelect(_pqField(bar, 'pqMin'), 'VersionTLS13');
        const max = _pqField(bar, 'pqMax');
        if (max && max.value && max.value !== 'VersionTLS13') _pqSetSelect(max, '');
        curves.value = s.strict.join('\n');
    } else {
        curves.value = '';
    }
    _pqTouch(curves);
    pqRefresh(bar);
}

function _pqOnEdit(e) {
    const id = e.target && e.target.id;
    if (!id) return;
    document.querySelectorAll('.pq-bar').forEach(bar => {
        if (bar.dataset.pqMin === id || bar.dataset.pqCurves === id) pqRefresh(bar);
    });
}

if (typeof document !== 'undefined' && document.addEventListener) {
    document.addEventListener('input', _pqOnEdit, true);
    document.addEventListener('change', _pqOnEdit, true);
}

function _tpTlsStrict(minVersion, curves) {
    const list = _pqNames(curves);
    return minVersion === 'VersionTLS13' || (list.length > 0 && list.every(tlsCurveIsPq));
}

function _gate38(el, open) {
    if (!el) return;
    el.style.display = open ? '' : 'none';
    el.querySelectorAll('input, select, textarea').forEach(f => { f.disabled = !open; });
}
