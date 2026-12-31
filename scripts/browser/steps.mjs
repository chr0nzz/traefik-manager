import { sleep } from './chrome.mjs';

export const PASSWORD = 'contract-pass-1';
export const SETTINGS_PARTS = {
    connection: [''], routes: [''], notifications: [''], agents: [''], about: [''], 'agent-keys': [''],
    system: ['crowdsec', 'logs', 'paths', 'tabs'], auth: ['password', 'apikeys', 'oidc'], backups: ['routes', 'static', 'certs', 'git'], ui: ['general', 'navbar', 'dashboard', 'tabs'],
    static: ['entrypoints', 'resolvers', 'plugins', 'providers', 'api', 'log', 'observability', 'system'],
};
const PROVIDER_DETAILS = ['Docker', 'Kubernetes', 'Swarm', 'Nomad', 'Ecs', 'ConsulCatalog', 'Redis', 'Etcd', 'Consul', 'Zookeeper', 'HttpProvider', 'FileExternal', 'Internal'];
export const NEVER_OPENED = {
    serverSwitcherMenu: 'hidden by the style sheet, the side bar has the servers',
};
const HEAVY = { live: '_allServices.length', services: "document.querySelectorAll('.route-card').length", certs: '_allCerts.length' };

export async function signIn(page, path = '/login') {
    page.step = 'sign in';
    await page.goto(path);
    await page.js(`document.querySelector('input[name=password]').value = ${JSON.stringify(PASSWORD)}; document.querySelector('input[name=password]').form.requestSubmit();`);
    await page.until("location.pathname.indexOf('/login') < 0 && document.readyState === 'complete' && typeof switchTab === 'function'", 20000);
    await page.settle();
}

export async function addAgent(page) {
    page.step = 'add an agent';
    return page.js(`const have = await (await fetch('/api/agents')).json(); if (have.agents.length) return have.agents[0].id;
        const r = await fetch('/api/agents', { method: 'POST', headers: { 'Content-Type': 'application/json', ..._csrfHeaders() }, body: JSON.stringify({ name: window.agentName || 'edge', url: 'http://stub:9000/_/agent', confirm_password: ${JSON.stringify(PASSWORD)} }) });
        const d = await r.json(); if (!r.ok) throw new Error(JSON.stringify(d)); return d.agent.id;`);
}

export async function* steps(page, agent) {
    const js = (code, quiet) => page.js(code).then(async v => { await page.settle(quiet); return v; });
    const step = async (name, code, quiet) => { page.step = name; await js(code, quiet); return name; };

    const tabs = await page.js('return TAB_DEFS.map(t => t.id)');
    for (const tab of tabs) {
        yield await step(`tab ${tab}`, `switchTab('${tab}')`);
        if (HEAVY[tab]) await page.until(HEAVY[tab]);
    }

    yield await step('routes, list', "switchTab('services'); if (_routeViewMode === 'grid') toggleRouteView()");
    yield await step('routes, cards', "if (_routeViewMode !== 'grid') toggleRouteView()");
    yield await step('route details', "openRouteDetailFromCard(document.querySelector('.route-card'))");
    yield await step('route menu', "closeRouteDetail(); const b = document.querySelector('.route-card [data-openurl]'); _openRouteMenu({ stopPropagation() {} }, b)");
    yield await step('raw editor', "_closeRouteMenu(); openRouteYamlEditor(document.querySelector('.route-card').dataset.rid)");
    await page.until("document.querySelector('#routeYamlPopoutEditor .monaco-editor')");
    yield await step('raw editor, refused', "_routeYamlMonaco.setValue('http: ['); await saveRouteYaml()");
    await page.until("document.getElementById('routeYamlRefusal').style.display === 'block'");
    yield await step('add a route', 'closeRouteYamlEditor(); await openModal()');
    for (const proto of ['tcp', 'udp', 'http']) yield await step(`add a route, ${proto}`, `setProtocol('${proto}'); for (const b of document.querySelectorAll('#appModal [onclick^="_routeTabClick"]')) if (b.offsetParent) b.click();`);
    yield await step('edit a route', "closeModal(); await handleEdit(document.querySelector('.route-card [data-app][onclick*=handleEdit]'))");
    yield await step('select routes', "closeModal(); toggleBulkMode(); toggleBulkSelect(document.querySelector('.route-card').dataset.rid)");
    yield await step('question before a delete', "_confirmWith({ title: 'x', message: 'y', notes: ['z'], okLabel: 'Delete', typeWord: 'w' }); toggleBulkMode()");
    yield await step('notice', "document.getElementById('customConfirmCancel').click(); _notice('x', 'y', ['z'])");
    await js("document.getElementById('customConfirmOk').click()");
    yield await step('password question', "_tmAskConfirmation({ error: 'x', confirm: { password: true, otp: true } }, async () => null)");
    await js("document.getElementById('tmConfirmCancel').click()");

    yield await step('middlewares, list', "switchTab('middlewares'); if (_mwViewMode === 'grid') toggleMwView()");
    yield await step('middlewares, cards', "if (_mwViewMode !== 'grid') toggleMwView()");
    yield await step('middleware details', "openMwDetail(document.querySelector('.mw-card'))");
    yield await step('edit a middleware', "closeMwDetail(); await handleMwEdit(document.querySelector('.mw-card [data-mw][onclick*=handleMwEdit]'))");
    yield await step('add a middleware', 'closeMwModal(); openMwModal()');
    const kinds = await page.js("return [...document.querySelectorAll('#mwModal select option')].map(o => o.value).filter(v => v && !v.startsWith('_'))");
    for (const kind of [...new Set(kinds)]) await page.js(`const s = [...document.querySelectorAll('#mwModal select')].find(s => [...s.options].some(o => o.value === ${JSON.stringify(kind)})); s.value = ${JSON.stringify(kind)}; s.dispatchEvent(new Event('change', { bubbles: true }));`);
    yield await step(`${kinds.length} kinds of middleware`, '');
    yield await step('templates', 'closeMwModal(); openTemplatesPanel()');
    yield await step('new template', 'await openTemplateEditor(null)');
    await js('closeTemplatesPanel()');

    yield await step('services, list', "switchTab('live'); if (_svcViewMode === 'grid') toggleSvcView()");
    yield await step('services, cards', "if (_svcViewMode !== 'grid') toggleSvcView()");
    yield await step('service details', 'openSvcDetail(0)');
    yield await step('add a service', 'closeSvcDetail(); await openServiceModal()');
    yield await step('edit a service', "closeServiceModal(); await openServiceModal(_allServices.find(s => (s.provider || '') === 'file' && s.loadBalancer))");
    await js('closeServiceModal()');

    for (const name of PROVIDER_DETAILS) {
        const tab = { HttpProvider: 'http_provider', FileExternal: 'file_external' }[name] || name.toLowerCase();
        yield await step(`${tab}, details`, `switchTab('${tab}'); await new Promise(r => setTimeout(r, 250)); await open${name}RouteDetail(0)`);
        await js('closeRouteDetail()');
    }

    yield await step('dashboard, icons', "switchTab('dashboard'); setDashPodDensity('icons')");
    yield await step('dashboard, rows', "setDashPodDensity('list')");
    yield await step('card settings', "rmOpenEditModal(document.querySelector('.dsk-row [data-rid]').dataset.rid)");
    for (const type of ['slug', 'url', 'auto']) yield await step(`card settings, icon ${type}`, `rmEditSetIconType('${type}')`);
    yield await step('groups', 'rmCloseEditModal(); rmOpenGroupsModal()');
    yield await step('rename a group', 'rmStartGroupEdit(0)');
    await js('rmCancelGroupEdit(); rmCloseGroupsModal()');

    yield await step('route map node', "switchTab('routemap'); await new Promise(r => setTimeout(r, 400)); document.querySelector('.rm-node-svc').dispatchEvent(new MouseEvent('mouseenter')); document.querySelector('.rm-node-svc').click()");
    yield await step('route map topology', "if (typeof closeRmNodeDetail === 'function') closeRmNodeDetail(); const n = document.querySelector('.rm-node-svc'); const live = window.rmLive; window.rmLive = null; n.click(); window.rmLive = live");
    await js("(window.rmClosePopup || (() => {}))(); document.getElementById('rmPopupOverlay').click()");

    yield await step('log line', "switchTab('logs'); await new Promise(r => setTimeout(r, 500)); openLogDetail(_logRows.find(Boolean))");
    await js('closeLogDetail()');
    yield await step('ban', "switchTab('crowdsec'); await new Promise(r => setTimeout(r, 500)); openCsBanModal('203.0.113.4')");
    await page.until("document.querySelectorAll('#tab-crowdsec .sig-ep-row').length > 3");
    yield await step('crowdsec, open rows', "closeCsBanModal(); [...document.querySelectorAll('#tab-crowdsec [data-atk]')].slice(0, 12).forEach(e => e.isConnected && e.click())");
    yield await step('certificates, select', "switchTab('certs'); await new Promise(r => setTimeout(r, 400)); if (_certCanDelete()) { toggleCertBulkMode(); toggleCertBulkMode(); }");
    yield await step('TLS profile', "switchTab('tls'); await new Promise(r => setTimeout(r, 400)); openTlsOptDetail(_tlsOptions[0])");
    yield await step('edit a TLS profile', 'closeTlsOptDetail(); openTlsOptionModal(_tlsOptions[0])');
    yield await step('ready for post-quantum only', `closeTlsOptionModal(); pqReadyOpen(); await new Promise(r => setTimeout(r, 300));
        document.querySelectorAll('#pqReady [data-pqr]').forEach(b => b.click());
        for (let i = 0; i < 100 && document.querySelector('#pqReady [data-pqr][aria-disabled=true]'); i++) await new Promise(r => setTimeout(r, 200));
        if (!document.querySelector('#pqReady .pqr-result')) console.error('the check shows no result');
        document.querySelectorAll('#pqReady details').forEach(d => d.open = true)`);
    yield await step('switch to post-quantum only, look', `document.querySelectorAll('#pqReady [data-pqs=look]').forEach(b => b.click());
        for (let i = 0; i < 100 && !document.querySelector('#pqReady .pqs-title, #pqReady .pqs-error'); i++) await new Promise(r => setTimeout(r, 200));
        if (!document.querySelector('#pqReady .pqs-title')) console.error('the switch shows nothing');
        document.querySelectorAll('#pqReady .pqs details').forEach(d => d.open = true);
        await new Promise(r => setTimeout(r, 1500))`);
    yield await step('plugin', "switchTab('plugins'); await new Promise(r => setTimeout(r, 400)); openPluginDetail(0)");
    yield await step('add a plugin', 'closePluginDetail(); openPluginForm()');
    yield await step('edit a plugin', 'closePluginForm(); openPluginForm(0)');
    await js('closePluginForm()');

    page.step = 'static config';
    await js("switchTab('static')");
    const sections = await page.js("return [...new Set([...document.querySelectorAll('[onclick*=openStaticAddForm]')].map(b => /openStaticAddForm\\('([^']+)/.exec(b.getAttribute('onclick'))?.[1]).filter(Boolean))]");
    for (const s of sections || []) yield await step(`static config, add ${s}`, `openStaticAddForm('${s}')`);
    for (const [s, name] of await page.js("return [...document.querySelectorAll('#tab-static [onclick*=openStaticEditForm]')].slice(0, 6).map((b, i) => [i, ''])") || []) {
        yield await step(`static config, edit ${s}${name}`, `[...document.querySelectorAll('#tab-static [onclick*=openStaticEditForm]')][${s}].click()`);
    }
    yield await step('static config, YAML', 'openStaticYamlPopout()');
    await page.until("document.querySelector('#staticYamlPopoutEditor .monaco-editor')");
    yield await step('trusted addresses', "(window.closeStaticYamlPopout || (() => { document.getElementById('staticYamlPopout').style.display = 'none'; }))(); openTrustedIpsHelper()");
    yield await step('git diff', "closeTrustedIpsModal(); openGitDiffPopout('abc1234', [{ filename: window.badFile || 'dynamic/a.yml', status: 'M', old: 'a: 1', new: 'a: 2' }, { filename: 'static/b.yml', status: 'A', old: '', new: 'b: 1' }])");
    await page.until("document.querySelector('#gitDiffPopoutEditor .monaco-diff-editor')");
    await js("(window.closeGitDiffPopout || (() => { document.getElementById('gitDiffPopout').style.display = 'none'; }))()");
    yield await step('restart overlay', "_showRestartOverlay()");
    await js('_hideRestartOverlay()');

    page.step = 'settings';
    await js("await openSettingsModal('connection')");
    for (const [pane, parts] of Object.entries(SETTINGS_PARTS)) {
        for (const part of parts) yield await step(`settings, ${pane} ${part}`, part ? `openSettingsChild('${pane}', '${part}')` : `switchSettingsPanel('${pane}')${pane === 'agents' ? "; loadAgentsList()" : ''}`);
    }
    yield await step('settings, language list', "openSettingsChild('ui', 'general'); toggleSettingsLangMenu(true)");
    yield await step('settings, git history', "openSettingsChild('backups', 'git'); loadGitStatus(); loadGitCommits()");
    yield await step('settings, notification channel', "switchSettingsPanel('notifications'); await new Promise(r => setTimeout(r, 300)); startAddChannel()");
    yield await step('settings, edit a channel', "editChannel('ch1')");
    yield await step('settings, API key form', "cancelChannelEdit(); openSettingsChild('auth', 'apikeys'); showAddApiKeyForm()");
    yield await step('settings, new agent', "switchSettingsPanel('agents'); startAddAgent()");
    for (const n of [1, 2, 3]) yield await step(`settings, new agent, page ${n}`, `showAgentWizStep(${n})`);
    yield await step('settings, agent', `await openAgentSetup('${agent}')`);
    yield await step('settings, agent, compose file', 'showAgentComposeConfig()');
    yield await step('settings, keys of the agent', `switchSettingsPanel('agents'); openAgentKeys('${agent}', 'edge'); showAddKeyForm()`);
    yield await step('settings, search', "closeAgentKeys(); const q = document.querySelector('#settingsModal input[type=search], #settingsSearch'); if (q) { q.value = 'zz'; filterSettings(); q.value = ''; filterSettings(); }");
    await js('closeSettingsModal()');

    yield await step('client address', 'openIpDiagModal()');
    yield await step('notifications', 'closeIpDiagModal(); toggleNotifPanel()');
    yield await step('shortcuts', 'toggleNotifPanel(); toggleShortcutsPanel()');
    yield await step('languages', "toggleShortcutsPanel(); if (!document.getElementById('langPickerBtn')?.offsetParent) toggleNavMore(); toggleLangMenu()");
    yield await step('more menu', "document.body.click(); if (!document.getElementById('navMoreMenu').offsetParent) toggleNavMore()");
    yield await step('menu of the phone', 'document.body.click(); toggleSideNavDrawer()');
    yield await step('dashboard options', `closeSideNavDrawer(); switchTab('dashboard'); await window.rmEnsureData(); rmOpenGroupsModal();
        for (const view of ['icons', 'list']) {
            const select = document.getElementById('dashView');
            select.value = view; select.dispatchEvent(new Event('change')); await new Promise(r => setTimeout(r, 600));
            if (!!document.querySelector('#dashPodsGrid .dsk-pod-icons') !== (view === 'icons') || select.value !== view) console.error('the dashboard does not show ' + view);
            if (!!document.getElementById('dashFields').offsetParent !== (view === 'list')) console.error('wrong row options for ' + view);
        }
        for (const box of document.querySelectorAll('#dashFields input')) box.click();
        for (const box of document.querySelectorAll('#dashFields input')) box.click();
        const names = () => [...document.querySelectorAll('#dashPodsGrid .dsk-pod')].map(p => p.dataset.pod).join('|');
        const was = names(), down = document.querySelector('#dashSections .nav-opt:first-child button:last-child');
        if (document.querySelectorAll('#dashSections .nav-opt').length !== document.querySelectorAll('#dashPodsGrid .dsk-pod').length) console.error('the panel does not list the sections of the dashboard');
        if (down && !down.disabled) { down.click(); await new Promise(r => setTimeout(r, 300)); if (was.includes('|') && names() === was) console.error('the sections did not move'); document.querySelector('#dashSections .nav-opt:first-child button:last-child').click(); await new Promise(r => setTimeout(r, 300)); }
        rmCloseGroupsModal();`);
    yield await step('customize, keyboard and panels', `const real = window.fetch, on = id => document.getElementById(id), wait = ms => new Promise(r => setTimeout(r, ms));
        window.fetch = (url, o) => o?.method === 'POST' && String(url).startsWith('/api/settings/ui') ? Promise.resolve(new Response('{}')) : real(url, o);
        rmOpenGroupsModal(); toggleCustomize(true);
        if (on('rmGroupsModal').classList.contains('open')) console.error('the dashboard settings stay open under the customize panel');
        toggleCustomize(false);
        for (const [open, id, close] of [[openModal, 'appModal', closeModal], [openMwModal, 'mwModal', closeMwModal]]) {
            open(); toggleCustomize(true); await wait(50);
            if (!on(id).classList.contains('open')) console.error('the customize panel closes the form ' + id);
            const asked = _confirmWith({ title: 'x', message: 'x' }); await wait(50);
            document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true })); await asked;
            if (!on(id).classList.contains('open') || !customizeOpen()) console.error('Escape for a question closes ' + id);
            toggleCustomize(false); close(); await wait(50);
            if (on('customConfirmOverlay').getClientRects().length) on('customConfirmOk').click();
        }
        toggleCustomize(true);
        const row = document.querySelector('#navOptions [data-tab=certs]').dataset.tab, find = q => document.querySelector('#navOptions [data-tab=' + row + '] ' + q);
        const order = () => navGroups().flatMap(g => g.tabs).indexOf(row), at = order();
        find('[data-move="1"]').focus(); document.activeElement.click(); document.activeElement.click();
        if (order() !== at + 2) console.error('the second press of the down arrow moves the tab back');
        find('[aria-pressed]').focus(); document.activeElement.click();
        if (document.activeElement !== find('[aria-pressed]')) console.error('pinning loses the focus');
        document.activeElement.click(); navSave('navOrder', []);
        on('navFold').focus(); on('navFold').dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
        if (customizeOpen()) console.error('Escape on a checkbox leaves the panel open');
        toggleCustomize(true); rmOpenGroupsModal();
        if (customizeOpen()) console.error('the customize panel stays open under the dashboard settings');
        const grid = on('dashPodsGrid'), columns = grid.dataset.columns, box = grid.parentElement, width = box.style.width;
        if (innerWidth >= 768) for (const n of ['2', '3', '4']) for (const w of [1600, 1000, 700, 400]) {
            grid.dataset.columns = n; box.style.width = w + 'px';
            const now = getComputedStyle(grid).gridTemplateColumns.split(' ').map(parseFloat);
            if (now.length > +n || (now.length > 1 && Math.min(...now) < 259)) console.error('columns ' + n + ' at ' + w + ': ' + now.join(' '));
            if (w === 1600 && now.length !== +n) console.error('columns ' + n + ' gives ' + now.length);
        }
        grid.dataset.columns = columns; box.style.width = width; rmCloseGroupsModal(); await wait(500); window.fetch = real;`);
    yield await step('customize', 'closeSideNavDrawer(); document.getElementById("customizeBtn").click()');
    yield await step('customize, every option', `const at = () => getComputedStyle(document.body).backgroundColor, seen = new Set();
        const count = document.querySelectorAll('.look-preset').length;
        for (let i = 0; i < count; i++) { document.querySelectorAll('.look-preset')[i].click(); seen.add(at()); }
        if (count < 6 || seen.size < 6) console.error('the presets do not change the page: ' + [...seen].join(' '));
        document.querySelectorAll('#lookSwatches button')[3].click();
        document.querySelector('[data-look=contrast][data-value=high]').click();
        document.querySelector('[data-look=contrast][data-value=normal]').click();
        document.querySelector('#lookSwatches button').click();
        document.querySelector('.look-preset').click();
        const sizes = () => ['.side-nav-item', '.side-nav-section', '.proto-btn', '.btn-primary', '.btn-secondary', '.input-field', '.filter-bar', '.sig-grid', '.dsk-row', '.look-line'].map(q => [q, [...document.querySelectorAll(q)].find(e => e.offsetHeight)?.offsetHeight || 0]);
        const roomy = sizes();
        document.querySelector('[data-look=density][data-value=compact]').click();
        sizes().forEach(([q, h], i) => { if (h > roomy[i][1]) console.error('compact is larger than comfortable: ' + q + ' ' + h + ' instead of ' + roomy[i][1]); });
        document.querySelector('[data-look=density][data-value=comfortable]').click();
        document.querySelector('#navOptions [data-tab=certs] [aria-pressed]').click();
        if (document.querySelector('#sideNavItems .side-nav-item').id !== 'sbtn-certs') console.error('a pinned tab is not first');
        document.querySelector('#navOptions [data-tab=certs] [aria-pressed]').click();
        document.querySelector('#navOptions [data-tab=certs] [data-move="1"]').click();
        document.querySelector('#navOptions [data-tab=certs] [data-move="-1"]').click();
        document.getElementById('navFold').click();
        document.getElementById('navFold').click();`);
    yield await step('customize, reset', `const wait = ms => new Promise(r => setTimeout(r, ms));
        const pods = () => [...document.querySelectorAll('#dashPodsGrid .dsk-pod')].map(p => p.dataset.pod).join('|');
        const sent = {}, real = window.fetch, kept = ['/api/settings/ui', '/api/settings/theme', '/api/dashboard/config'];
        window.fetch = (url, o) => {
            const path = String(url).split('?')[0];
            if (o?.method !== 'POST' && path === '/api/dashboard/config' && sent[path]) return Promise.resolve(new Response(JSON.stringify(sent[path])));
            if (o?.method !== 'POST' || !kept.includes(path)) return real(url, o);
            const body = JSON.parse(o.body);
            sent[path] = path === '/api/settings/ui' ? { ...sent[path], ...body.ui_prefs } : body;
            return Promise.resolve(new Response('{}', { headers: { 'Content-Type': 'application/json' } }));
        };
        switchTab('dashboard'); await window.rmEnsureData(true, { services: true }); await window.dashResetOrder();
        const names = pods().split('|'), wanted = JSON.stringify(CUSTOMIZE_KEYS.map(k => TM_PREF_DEFAULTS[k]));
        setTheme('light'); setLook('themePreset', 'clay'); setLook('accentColor', '#e0699f'); setLook('contrast', 'high'); setDensity('compact');
        navPin('certs'); navMove('certs', 1); navSave('navHidden', ['live']); navSave('navFoldProviders', true); navSave('startTab', 'certs');
        setDashPodDensity('icons'); dashSetColumns('2'); tmSetPref('dashFields', ['service']); await dashMoveSection(names[0], names[1]); await wait(900);
        const changed = pods();
        if (changed === names.join('|')) console.error('the sections did not move before the reset');
        document.getElementById('lookReset').click(); await wait(200); document.getElementById('customConfirmCancel').click(); await wait(600);
        if (tmPref('themePreset') !== 'clay' || pods() !== changed) console.error('a cancelled reset changes something');
        document.getElementById('lookReset').click(); await wait(200); document.getElementById('customConfirmOk').click(); await wait(1500); window.fetch = real;
        if (JSON.stringify(CUSTOMIZE_KEYS.map(k => tmPref(k))) !== wanted) console.error('the reset leaves options in the page');
        const saved = JSON.stringify(CUSTOMIZE_KEYS.map(k => sent['/api/settings/ui']?.[k]));
        if (saved !== wanted || sent['/api/settings/theme']?.default_theme !== 'dark') console.error('the reset is not saved: ' + saved);
        if (pods() !== names.join('|')) console.error('the reset leaves the order of the sections: ' + pods());
        if (document.documentElement.classList.contains('tm-compact')) console.error('the reset leaves the look');
        if (document.querySelector('#dashPodsGrid .dsk-pod-icons')) console.error('the reset leaves the icons');
        const config = sent['/api/dashboard/config'] || {};
        if (config.group_order?.length !== 0 || !config.custom_groups?.length || !Object.keys(config.route_overrides || {}).length) console.error('the reset leaves the order or removes groups');`);
    yield await step('stat card pop-ups', `toggleCustomize(false); const wait = ms => new Promise(r => setTimeout(r, ms)), tip = () => document.getElementById('tmTip');
        const over = (el, type) => el.dispatchEvent(new PointerEvent(type || 'pointerover', { bubbles: true, pointerType: type ? 'touch' : 'mouse' }));
        for (const tab of ['dashboard', 'logs', 'crowdsec']) {
            switchTab(tab); await wait(900);
            const strips = [...document.querySelectorAll('#statsPanel .sig-strip, .tab-content.active .sig-strip')].filter(e => e.getClientRects().length);
            if (!strips.length) { console.error('no strips on ' + tab); continue; }
            const bare = strips.flatMap(s => [...s.querySelectorAll('.sig-cell')]).filter(c => !c.dataset.tip);
            if (bare.length) console.error(bare.length + ' dots without a pop-up on ' + tab);
            const all = () => [...document.querySelectorAll('#statsPanel .sig-strip, .tab-content.active .sig-strip')].filter(e => e.getClientRects().length && e.querySelectorAll('.sig-cell').length > 1);
            const shows = async act => { for (let i = 0; i < 5; i++) { const strip = all()[0]; if (!strip) return true; act(strip); await wait(250); if (strip.isConnected) return tip().classList.contains('on') && !!tip().textContent.trim() && !!strip.querySelector('.tm-tip-on'); } return false; };
            all()[0]?.scrollIntoView({ block: 'center' }); await wait(150);
            if (!await shows(strip => over(strip.querySelector('.sig-cell')))) console.error('no pop-up on ' + tab);
            const box = tip().getBoundingClientRect();
            if (box.left < 0 || box.top < 0 || box.right > innerWidth + 1 || box.bottom > innerHeight + 1) console.error('the pop-up leaves the window on ' + tab);
            document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
            if (tip().classList.contains('on')) console.error('Escape leaves the pop-up open');
            const key = document.documentElement.dir === 'rtl' ? 'ArrowLeft' : 'ArrowRight';
            if (!await shows(strip => { strip.focus(); for (let i = 0; i < 2; i++) strip.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true })); })) console.error('the arrow keys show no pop-up on ' + tab);
            document.activeElement?.blur(); await wait(50);
            if (!await shows(strip => { if (!strip.querySelector('.tm-tip-on')) over(strip.querySelector('.sig-cell'), 'pointerdown'); })) console.error('a touch shows no pop-up on ' + tab);
            over(document.body, 'pointerdown');
            if (tip().classList.contains('on')) console.error('a touch elsewhere leaves the pop-up open');
        }
        switchTab('dashboard'); await wait(300);
        const flag = document.querySelector('#statsPanel .sig-flag[title]');
        if (flag) { const was = flag.title; over(flag); await wait(250); if (flag.title) console.error('the tooltip of the browser stays'); over(document.body); await wait(50); if (flag.title !== was) console.error('the title is not put back'); }`);
    page.step = 'reload right after a choice';
    await js("tmSetPref('dashColumns', '3')");
    await page.goto((await page.js('return location.href')).slice(page.base.length));
    const kept = await page.js("return tmPref('dashColumns')");
    if (kept !== '3') page.problem('lost', 'the page shows ' + kept + ' after a quick reload');
    await js("tmSetPref('dashColumns', 'auto'); await new Promise(r => setTimeout(r, 700))");
    yield page.step;
    yield await step('toasts', "toggleCustomize(false); showToast('saved', 'success', false); showToast('refused', 'error', false)");
    yield await step('every refresh button', "for (const tab of TAB_DEFS) { switchTab(tab.id); for (const b of document.querySelectorAll('#tab-' + tab.id + ' button[onclick^=refresh]')) if (b.offsetParent) b.click(); await new Promise(r => setTimeout(r, 60)); }");
    yield await step('agent', `switchTab('dashboard'); rmOpenGroupsModal(); switchServer('${agent}'); switchTab('services');
        if (document.getElementById('rmGroupsModal').classList.contains('open')) console.error('the dashboard settings of the host stay open for the agent');`);
    await page.until("document.getElementById('configErrorBanner').style.display === 'block'");
    for (const tab of ['dashboard', 'routemap', 'middlewares', 'live', 'certs', 'tls']) yield await step(`agent, tab ${tab}`, `switchTab('${tab}')`);
    yield await step('host again', "switchServer(null); switchTab('services')");
}

export async function apiPage(page) {
    page.step = 'API page';
    await page.goto('/api');
    await page.until("document.querySelector('#tm-app .scalar-app, #tm-app .scalar-api-reference, .scalar-app')", 20000);
    await page.until("document.body.textContent.includes('Traefik Manager API')", 20000);
    await sleep(300);
}
