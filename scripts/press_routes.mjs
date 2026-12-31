import vm from 'node:vm';
import { createInterface } from 'node:readline';

const base = process.argv[2];
if (!base) {
    console.error('usage: node scripts/press_routes.mjs <address of a running Traefik Manager>\nIt reads one JSON question per line, tests/test_route_page_actions.py asks them.');
    process.exit(2);
}
const jar = new Map();
const sent = [];

const fakes = [];
let after = null;

async function send(url, init = {}) {
    const headers = { ...(init.headers || {}), Cookie: [...jar].map(([k, v]) => `${k}=${v}`).join('; ') };
    const path = String(url).startsWith('http') ? String(url).replace(base, '') : String(url);
    let body = init.body;
    if (body instanceof FormData) {
        const plain = new URLSearchParams();
        for (const [k, v] of body.entries()) plain.append(k, v);
        body = plain;
    }
    if (init.method && init.method !== 'GET') sent.push({ method: init.method, path, body: body instanceof URLSearchParams ? Object.fromEntries(body) : JSON.parse(body || 'null') });
    else if (/\/raw(\?|$)/.test(path)) sent.push({ method: 'GET', path });
    const fake = fakes.find(f => path.startsWith(f.path) && (init.method || 'GET') === (f.method || 'GET'));
    const reply = fake ? new Response(JSON.stringify(fake.body), { status: fake.status || 200 }) : await fetch(base + path, { method: init.method || 'GET', headers, body, redirect: 'manual' });
    for (const line of reply.headers.getSetCookie()) { const [k, ...v] = line.split(';')[0].split('='); jar.set(k, v.join('=')); }
    if (sent.length && !sent.at(-1).status && sent.at(-1).path === path) sent.at(-1).status = reply.status;
    if (after && path.startsWith(after.path)) { const { how } = after; after = null; run(how); }
    return reply;
}

const unescape = s => s.replace(/&quot;/g, '"').replace(/&#0?39;|&#x27;/g, "'").replace(/&#34;/g, '"').replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&');
const attrs = tag => Object.fromEntries([...tag.matchAll(/([a-zA-Z-]+)(?:="([^"]*)"|='([^']*)')?/g)].slice(1).map(m => [m[1].toLowerCase(), unescape(m[2] ?? m[3] ?? '')]));

function element(start = {}) {
    const listed = new Set((start.class || '').split(' ').filter(Boolean));
    const own = {
        attributes: start, id: start.id || '', name: start.name || '', type: start.type || '', value: start.value ?? '', checked: 'checked' in start, disabled: 'disabled' in start,
        style: { setProperty() {}, removeProperty() {}, getPropertyValue: () => '' }, dataset: Object.fromEntries(Object.entries(start).filter(([k]) => k.startsWith('data-')).map(([k, v]) => [k.slice(5).replace(/-(.)/g, (_, c) => c.toUpperCase()), v])),
        innerHTML: '', textContent: '', className: start.class || '', options: [], children: [], childNodes: [], files: [], selectedOptions: [], scrollTop: 0, offsetWidth: 0, offsetHeight: 0,
        classList: { add: (...c) => c.forEach(x => listed.add(x)), remove: (...c) => c.forEach(x => listed.delete(x)), contains: c => listed.has(c), toggle: (c, on) => { const now = on ?? !listed.has(c); listed[now ? 'add' : 'delete'](c); return now; } },
        getAttribute: k => start[k] ?? null, setAttribute: (k, v) => { start[k] = String(v); }, removeAttribute: k => { delete start[k]; }, hasAttribute: k => k in start,
        getBoundingClientRect: () => ({ left: 0, right: 0, top: 0, bottom: 0, width: 0, height: 0 }), querySelectorAll: () => [], querySelector: () => null, firstElementChild: null, closest: () => null, contains: () => false, matches: () => false,
    };
    return new Proxy(own, { get: (o, k) => k in o || typeof k === 'symbol' ? o[k] : k === 'parentElement' || k === 'parentNode' ? element() : k === 'nextElementSibling' || k === 'firstChild' ? null : () => undefined, set: (o, k, v) => { o[k] = v; return true; } });
}

const page = await (await send('/')).text();
const form = page.slice(page.lastIndexOf('<form', page.indexOf('saveRouteAjax(')), page.indexOf('</form>', page.indexOf('saveRouteAjax(')));
const byId = new Map(), fields = [];
for (const [tag] of form.matchAll(/<(?:input|select|textarea)\b(?:[^>"']|"[^"]*"|'[^']*')*>/g)) {
    const el = element(attrs(tag));
    if (el.id) byId.set(el.id, el);
    if (el.name) fields.push(el);
}
const token = /<meta name="csrf-token" content="([^"]*)"/.exec(page)[1];
const byIdOrNew = id => { if (!byId.has(id)) byId.set(id, element({ id })); return byId.get(id); };
const cards = () => [...byIdOrNew('routeGrid').innerHTML.matchAll(/<(?:div|article|tr|a)\b(?:[^>"']|"[^"]*"|'[^']*')*>/g)].filter(m => m[0].includes(' data-rid="')).map(m => ({ at: m.index, el: element(attrs(m[0])) }));

class Form extends FormData {
    constructor(from) {
        super();
        if (!from) return;
        for (const el of fields) if (!el.disabled && (!/^(checkbox|radio)$/.test(el.type) || el.checked)) this.append(el.name, el.value || (el.type === 'checkbox' ? 'true' : ''));
    }
}

const picks = sel => {
    const want = [...sel.matchAll(/\[data-([a-z]+)="((?:[^"\\]|\\.)*)"\]/g)].map(m => [m[1], m[2].replace(/\\(.)/g, '$1')]);
    return cards().map(c => c.el).filter(el => want.every(([k, v]) => el.dataset[k] === v));
};
const panels = [...page.matchAll(/<div\b(?:[^>"']|"[^"]*"|'[^']*')*>/g)].map(m => attrs(m[0])).filter(at => at.id && /(^| )(detail-panel|modal-overlay)( |$)/.test(at.class || '')).map(at => at.id);
const store = () => { const m = new Map(); return { getItem: k => m.get(k) ?? null, setItem: (k, v) => m.set(k, String(v)), removeItem: k => m.delete(k), key: () => null, get length() { return m.size; } }; };
const built = [], clicks = [], panel = [];
byIdOrNew('rmNodeDetailBody').addEventListener = (type, on) => panel.push(on);
const document = new Proxy({
    documentElement: element(), body: element(), head: element(), title: '', readyState: 'complete', hidden: false, activeElement: null, cookie: '',
    getElementById: id => id === 'i18n-catalog' ? null : byIdOrNew(id),
    querySelector: sel => sel.startsWith('meta[name="csrf-token"]') ? { content: token } : sel.startsWith('.route-card') ? picks(sel)[0] || null : null,
    querySelectorAll: sel => sel.startsWith('.route-card') ? picks(sel) : sel.includes('.detail-panel') ? panels.map(byIdOrNew).filter(el => !sel.includes('.open') || el.classList.contains('open')) : [],
    createElement: () => { const el = element(); built.push(el); return el; }, addEventListener(type, on) { if (type === 'click') clicks.push(on); }, removeEventListener() {},
}, { get: (o, k) => k in o ? o[k] : () => undefined });
const quiet = { log() {}, info() {}, warn() {}, debug() {}, error: (...a) => { if (process.env.PAGE_DEBUG) console.error(...a); } };
const world = {
    document, console: quiet, fetch: send, FormData: Form, URLSearchParams, URL, Blob, Headers, AbortController, TextEncoder, TextDecoder, Intl, performance, structuredClone, btoa, atob,
    localStorage: store(), sessionStorage: store(), location: { href: base + '/', origin: base, pathname: '/', search: '', hash: '', protocol: 'http:', host: new URL(base).host, reload() {} },
    history: { replaceState() {}, pushState() {} }, navigator: { userAgent: 'test', language: 'en', languages: ['en'], clipboard: {} }, CSS: { escape: s => String(s).replace(/["\\]/g, '\\$&') },
    matchMedia: () => ({ matches: false, addEventListener() {}, addListener() {} }), getComputedStyle: () => ({ getPropertyValue: () => '' }), requestAnimationFrame: () => 0, cancelAnimationFrame() {},
    setTimeout: (f, ms) => ms > 50 ? 0 : setTimeout(f, ms), clearTimeout, setInterval: () => 0, clearInterval() {}, queueMicrotask, addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    innerWidth: 1400, innerHeight: 900, scrollTo() {}, IntersectionObserver: class { observe() {} disconnect() {} }, ResizeObserver: class { observe() {} disconnect() {} }, MutationObserver: class { observe() {} disconnect() {} },
    Option: function (text, value) { return element({ value: value ?? text }); }, Image: class {},
    EventSource: class { close() {} addEventListener() {} }, CustomEvent: class {}, Event: class {}, Element: class {}, HTMLElement: class {}, Node: class {},
};
world.require = Object.assign(() => {}, { config() {} });
world.window = world.self = world.globalThis = world;
vm.createContext(world);
const run = (code, name = 'page') => vm.runInContext(code, world, { filename: name });

for (const m of page.matchAll(/<script\b((?:[^>"']|"[^"]*"|'[^']*')*)>([\s\S]*?)<\/script>/g)) {
    const at = attrs('<script ' + m[1] + '>');
    if (at.type && at.type !== 'text/javascript') continue;
    const src = at.src;
    if (src && !src.includes('/static/js/')) continue;
    try { run(src ? await (await send(src)).text() : m[2], src || 'inline'); } catch (e) { quiet.error(src || 'inline', e); }
}
for (const name of ['handleEdit', 'saveRouteAjax', 'renderRouteGrid', '_openRouteMenu', 'toggleBulkMode', 'bulkDelete', 'bulkEnable', 'bulkDisable', 'onRouteConfigFileChange', 'setProtocol', 'openRouteYamlEditor', '_postRouteYaml']) {
    if (run(`typeof ${name}`) !== 'function') { console.error('the page has no ' + name); process.exit(1); }
}
run('__confirmWith = _confirmWith; __refreshRoutes = refreshRoutes;');
run(`_confirmWith = async () => ({ ok: true, checked: false }); _notice = async text => { __said.push(String(text)); }; showToast = text => { __said.push(String(text)); }; refreshRoutes = () => {}; fetchNotifications = () => {}; _syncPopoutOpen = () => {}; __said = [];`);

async function list(agent, switched) {
    if (!switched) run(`_activeAgent = ${agent ? JSON.stringify({ id: agent, name: agent }) : 'null'}`);
    const reply = await (await send(agent ? `/api/agents/${agent}/routes` : '/api/routes')).json();
    world.__apps = (reply.apps || []).filter(a => !a.provider || a.provider === 'file');
    run('renderRouteGrid(__apps)');
    return world.__apps;
}

const card = app => {
    const html = byIdOrNew('routeGrid').innerHTML, all = cards();
    const i = all.findIndex(({ el }) => el.dataset.rid === app.id && el.dataset.protocol === (app.protocol || 'http') && el.dataset.enabled === String(app.enabled !== false) && (el.dataset.configfile || '') === (app.configFile || ''));
    if (i < 0) throw new Error('no card for ' + app.id + (process.env.PAGE_DEBUG ? ' in ' + html.slice(0, 1500) : ''));
    return html.slice(all[i].at, all[i + 1]?.at);
};
const press = async (html, name, attr = 'onclick') => {
    for (const [tag] of html.matchAll(/<\w+\b(?:[^>"']|"[^"]*"|'[^']*')*>/g)) {
        const at = attrs(tag);
        if (!(at[attr] || '').includes(name + '(')) continue;
        world.__this = element(at);
        world.event = { target: element(at), stopPropagation() {}, preventDefault() {}, currentTarget: element(at) };
        const code = at[attr];
        return await run(`(async function () { const out = []; ${code.replace(new RegExp('(^|[;{])\\s*' + name + '\\('), `$1 out.push(${name}(`).replace(/(out\.push\([\s\S]*?\))(?=;|\}|$)/, '$1)')}; await Promise.all(out); }).call(__this)`);
    }
    throw new Error('no button for ' + name);
};
const menu = async app => {
    await press(card(app), '_openRouteMenu');
    return byIdOrNew('routeActionsMenu').innerHTML;
};
class Graph {
    constructor() { this.v = new Map(); this.e = []; this.label = {}; }
    setGraph(x) { this.label = x; } graph() { return this.label; } setDefaultEdgeLabel() {}
    setNode(id, x) { this.v.set(id, x); } hasNode(id) { return this.v.has(id); } node(id) { return this.v.get(id); } nodes() { return [...this.v.keys()]; }
    setEdge(v, w, x, name) { this.e.push({ v, w, name, x }); } hasEdge(v, w, name) { return this.e.some(e => e.v === v && e.w === w && e.name === name); }
    edges() { return this.e; } edge(e) { return e.x; }
}
world.dagre = { graphlib: { Graph }, layout(g) { Object.assign(g.label, { width: 10, height: 10 }); g.nodes().forEach(id => Object.assign(g.node(id), { x: 0, y: 0 })); } };

const isApp = (x, app) => x && x.id === app.id && (x.protocol || 'http') === (app.protocol || 'http') && (x.configFile || '') === (app.configFile || '') && (x.enabled !== false) === (app.enabled !== false);
const pressed = (html, has) => {
    for (const [tag] of html.matchAll(/<button\b(?:[^>"']|"[^"]*"|'[^']*')*>/g)) if (has(attrs(tag))) return element(attrs(tag));
    throw new Error('no such button');
};
const click = (on, button) => on({ target: { closest: sel => sel === '[data-dsk]' || sel === 'button' ? button : null }, preventDefault() {}, stopPropagation() {} });

byId.set('rmMeasure', element({ id: 'rmMeasure' }));
byId.get('rmMeasure').firstElementChild = element();
const createElement = document.createElement;
document.createElement = () => { const el = createElement(); el.querySelector = () => element(); return el; };

async function dashboardRow(app, act) {
    run('window.rmInvalidateData()');
    byIdOrNew('dashPodsContainer');
    byId.set('tab-dashboard', new Proxy(byIdOrNew('tab-dashboard'), { get: (o, k) => k === 'contains' ? () => true : o[k] }));
    await run('window.refreshDashboardTab()');
    built.length = 0;
    run(`window.dashFilterProto(${JSON.stringify(app.protocol || 'http')})`);
    const rows = built.filter(el => el.className === 'dsk-row' && el.innerHTML.includes('dsk-name">' + app.name + '<') || el.className === 'dsk-row' && el.innerHTML.includes('>' + app.name + '</a>'));
    const mine = rows.filter(el => (!app.configFile || el.title.split(' \u00b7 ').includes(app.configFile)) && (el.dataset.health === 'idle') === (app.enabled === false));
    if (mine.length !== 1) throw new Error(`${mine.length} rows on the dashboard for ${app.id}`);
    const button = pressed(mine[0].innerHTML, at => (at['data-dsk'] || '').includes('act=' + act));
    clicks.forEach(on => click(on, button));
}

async function drawMap() {
    run('window.rmInvalidateData()');
    const cols = element({ id: 'rmCols' }), shown = [];
    cols.appendChild = wrap => {
        const part = element(attrs(/<div\b(?:[^>"']|"[^"]*"|'[^']*')*>/.exec(wrap.innerHTML)[0]));
        part.on = {};
        part.addEventListener = (type, on) => { part.on[type] = on; };
        shown.push(part);
    };
    cols.querySelectorAll = sel => shown.filter(x => sel === '[data-routeid]' ? 'routeid' in x.dataset : sel.split(',').some(c => x.classList.contains(c.trim().slice(1))));
    byId.set('rmCols', cols);
    const body = byIdOrNew('rmNodeDetailBody');
    body.innerHTML = '';
    byId.set('tab-routemap', element({ id: 'tab-routemap', class: 'active' }));
    await run('window.refreshRoutemapTab(true)');
    return { shown, body, g: run('window._rmLiveApi.graph()') };
}

async function mapRoutes() {
    const { g } = await drawMap();
    return g.nodes().map(id => g.node(id).route).filter(Boolean).map(x => [x.id, x.protocol, x.configFile || '']);
}

async function mapNode(app) {
    const { shown, body, g } = await drawMap();
    const at = g.nodes().findIndex(id => isApp(g.node(id).route, app));
    if (at < 0) throw new Error(`${app.id} ${app.protocol} ${app.configFile} is not on the map`);
    const node = shown[at];
    node.on.click.call(node, { stopPropagation() {} });
    if (body.innerHTML.includes('data-act="route"')) panel.forEach(on => click(on, pressed(body.innerHTML, x => x['data-act'] === 'route')));
}

const opened = () => { const x = run('_currentDetailApp'); return x ? { id: x.id, protocol: x.protocol, configFile: x.configFile || '', enabled: x.enabled } : null; };
const openers = {
    details: async app => press(card(app), 'openRouteDetailFromCard'),
    dashboard: async app => dashboardRow(app, 'info'),
    map: mapNode,
};
run('__handleEdit = handleEdit; handleEdit = button => (__editing = __handleEdit(button));');
async function openForm(app, from) {
    run('__editing = null');
    if (!from) return press(card(app), 'handleEdit');
    if (from === 'card settings') {
        await dashboardRow(app, 'edit');
        run('window.rmEditOpenRoute()');
        return run('__editing');
    }
    run('_currentDetailApp = null');
    await openers[from](app);
    const shown = opened();
    if (!shown) throw new Error(`the ${from} opened no route: ${run('__said.slice()')}`);
    if (!isApp(shown, app)) throw new Error(`the ${from} opened ${JSON.stringify(shown)}, not ${JSON.stringify([app.id, app.protocol, app.configFile, app.enabled])}`);
    byIdOrNew('detailEditBtn').onclick();
    await run('__editing');
}
let from = '';
const edit = async (app, change) => {
    await openForm(app, from);
    const rule = byIdOrNew('httpRule');
    rule.disabled = false;
    rule.value ||= app.rule || '';
    change();
    const target = byIdOrNew('routeForm');
    target.querySelector = () => element();
    target.action = '/save';
    world.__form = target;
    await run('saveRouteAjax({ preventDefault() {}, target: __form })');
};
const pick = file => { world.__sel = { value: file }; run('onRouteConfigFileChange(__sel)'); };
const acts = {
    edit: app => edit(app, () => {
        const [id, value] = { http: ['httpRule', 'Host(`edited.example.com`)'], tcp: ['tcpRule', 'HostSNI(`edited.example.com`)'], udp: ['entryPointsUdp', 'edited'] }[app.protocol];
        byIdOrNew(id).value = value;
    }),
    rename: app => edit(app, () => { byIdOrNew('serviceName').value = 'fresh'; }),
    move: (app, to) => edit(app, () => pick(to)),
    type: app => edit(app, () => {
        run(`setProtocol('tcp')`);
        for (const [id, v] of [['tcpRule', 'HostSNI(`*`)'], ['targetIpTcp', '10.9.9.9'], ['targetPortTcp', '99']]) byIdOrNew(id).value = v;
    }),
    delete: async app => press(await menu(app), 'deleteRoute'),
    off: app => press(card(app), 'toggleRoute'),
    on: app => press(card(app), 'toggleRoute'),
    raw: async app => {
        world.__raw = null;
        run(`_renderRouteYamlOrigins = () => {}; _openMonaco = undefined;`);
        await press(await menu(app), 'openRouteYamlEditor');
        const seen = sent.at(-1);
        if (seen.status !== 200) return;
        const shown = await (await send(seen.path)).json();
        sent.pop();
        world.__raw = shown.raw.replace('10.0.0.1', '10.9.9.9');
        world.__prints = shown.fingerprints || {};
        run('_routeYamlFingerprints = __prints');
        const reply = await run(`_postRouteYaml(__raw, { applyShared: true, applyRename: false })`);
        if (!reply.ok) run('__said').push(await reply.text());
    },
};
const chip = async (kind, item) => {
    run('_currentDetailApp = null');
    byIdOrNew('searchRoutes').value = '';
    world.__item = item;
    const show = {
        service: ['_allServices = [__item]; openSvcDetail(0)', 'svcDetailBody'],
        middleware: ['openMwDetail({ getAttribute: () => JSON.stringify(__item) })', 'mwDetailContent'],
        tls: ['openTlsOptDetail(__item)', 'tlsOptDetailContent'],
    }[kind];
    run(show[0]);
    const html = byIdOrNew(show[1]).innerHTML, button = pressed(html, at => (at.class || '').includes('route-deep-chip'));
    world.__this = button;
    run(`(function () { ${button.attributes.onclick} }).call(__this)`);
    return { opened: opened(), search: byIdOrNew('searchRoutes').value, chips: (html.match(/route-deep-chip/g) || []).length };
};
const bulk = async (apps, how) => {
    run('if (!_bulkMode) toggleBulkMode()');
    for (const app of apps) await press(card(app), 'toggleBulkSelect', 'onchange');
    await run(`${how}()`);
    run('if (_bulkMode) toggleBulkMode()');
};
const HOST = 'switchServer(null)';
const formEvent = '{ preventDefault() {}, target: __form }';
const opens = {
    'bulk on': async apps => { run('if (!_bulkMode) toggleBulkMode()'); for (const app of apps) await press(card(app), 'toggleBulkSelect', 'onchange'); },
    'route form': async ([app]) => openForm(app, ''),
    'raw editor': async ([app]) => { run('_renderRouteYamlOrigins = () => {}; _initRouteYamlMonaco = text => { _routeYamlContent = text; }'); await press(await menu(app), 'openRouteYamlEditor'); },
    'raw editor that loads': async ([app]) => { run('_renderRouteYamlOrigins = () => {}; _initRouteYamlMonaco = text => { _routeYamlContent = text; }'); after = { path: '/api/agents/proxy/a1/routes/', how: HOST }; await press(await menu(app), 'openRouteYamlEditor'); },
    'route delete': async () => {},
    'middleware form': async () => run(`openMwModal(); setMwMode('yaml'); for (const [id, v] of [['middlewareName', 'fresh'], ['middlewareContent', 'compress: {}'], ['mwConfigFile', 'a.yml'], ['mwCurrentMode', 'yaml']]) document.getElementById(id).value = v`),
    'middleware delete': async () => {},
    'service form': async () => run(`_collectServiceRows = () => [{ kind: 'manual', address: '10.0.0.1:80', scheme: 'http' }]; openServiceModal({ name: 'web-http@file', loadBalancer: { servers: [{ url: 'http://10.0.0.1:80' }] } })`),
    'service delete': async () => {},
    'TLS profile form': async () => run(`openTlsOptionModal({ name: 'strict', minVersion: 'VersionTLS12' })`),
    'TLS profile delete': async () => {},
    'plugin form': async () => run(`_allPlugins = [{ name: 'p', moduleName: 'github.com/a/b', version: 'v1' }]; openPluginForm(0)`),
    'plugin removal': async () => run('_allMiddlewares = []'),
    'static config': async () => { fakes.push({ path: '/api/agents/proxy/a1/static', body: { content: 'agent: true' } }); await run('openStaticYamlPopoutFromShortcut()'); run('_staticMonaco = null'); },
    'static section': async () => { fakes.push({ path: '/api/agents/proxy/a1/static', body: { content: 'agent: true' } }); await run('openStaticYamlPopoutFromShortcut()'); run('_staticMonaco = null'); },
    'ban': async () => run(`openCsBanModal('10.1.1.1')`),
    'unban': async () => run(`_csPaintedKey = _tabCacheKey('crowdsec')`),
};
opens['bulk off'] = opens['bulk delete'] = opens['bulk delete, asked'] = opens['bulk on'];
const asks = `switchServer(null); return { ok: ++_asked < 4, checked: false };`;
const acting = {
    'bulk on': () => run('bulkEnable()'), 'bulk off': () => run('bulkDisable()'), 'bulk delete': () => run('bulkDelete()'),
    'bulk delete, asked': () => run(`_confirmWith = async () => { ${asks} }; bulkDelete()`),
    'route form': () => run(`saveRouteAjax(${formEvent})`), 'raw editor': () => run('saveRouteYaml()'), 'raw editor that loads': () => run('saveRouteYaml()'),
    'route delete': ([app]) => run(`_confirmWith = async () => { ${asks} }; deleteRoute(${JSON.stringify(app.id)}, ${JSON.stringify(app.configFile || '')}, 'http', true)`),
    'middleware form': () => run(`saveMwAjax(${formEvent})`),
    'middleware delete': () => { fakes.push({ path: '/delete-middleware/auth', method: 'POST', status: 409, body: { ok: false, inUseBy: ['web'] } }); return run(`_confirmWith = async () => { if (++_asked === 2) switchServer(null); return { ok: _asked < 4 }; }; deleteMw('auth', 'a.yml', 'http')`); },
    'service form': () => run('saveServiceModal()'),
    'service delete': () => { fakes.push({ path: '/api/services/web', method: 'DELETE', status: 409, body: { ok: false, inUseBy: ['web'] } }); return run(`_confirmWith = async () => { ${asks} }; _sendServiceDelete('web', false)`); },
    'TLS profile form': () => run('saveTlsOption()'),
    'TLS profile delete': () => { fakes.push({ path: '/api/tls-options/strict', method: 'DELETE', status: 409, body: { ok: false, needsConfirm: true, message: 'used' } }); return run(`confirm = () => true; _confirmWith = async () => { ${asks} }; deleteTlsOption('strict', 'a.yml')`); },
    'plugin form': () => run('savePlugin()'),
    'plugin removal': () => { fakes.push({ path: '/api/agents/proxy/a1/static', body: { content: 'agent: true' } }); after = { path: '/api/agents/proxy/a1/static', how: HOST }; return run(`deletePlugin('p')`); },
    'static config': () => run('saveStaticConfig()'),
    'static section': () => run(`removeStaticItem('entrypoints', 'web')`),
    'ban': () => run('submitCsBan()'),
    'unban': () => run(`_confirmWith = async () => { ${asks} }; csUnban(7)`),
};
const during = ['bulk delete, asked', 'route delete', 'raw editor that loads', 'middleware delete', 'service delete', 'TLS profile delete', 'plugin removal', 'unban'];
const agents = names => run(`_updateServerSwitcherList(${JSON.stringify(names.map(([id, name]) => ({ id, name, url: 'http://' + id })))})`);
async function onAgent() {
    agents([['a1', 'edge']]);
    run(`_updateServerSwitcherList(_agentList); switchServer('a1')`);
    return list('a1', true);
}
async function switched(ask) {
    run(`__leave = window.__leave || (typeof _leaveServer === 'function' ? _leaveServer : () => {}); _leaveServer = __leave; __ask = window.__ask || _confirmWith`);
    fakes.length = 0;
    run('_asked = 0');
    let apps = await onAgent();
    const which = apps.filter(a => ask.rows.some(r => r.name === a.name && r.protocol === a.protocol));
    world.__form = Object.assign(byIdOrNew(ask.what === 'route form' ? 'routeForm' : 'mwForm'), { action: ask.what === 'route form' ? '/save' : '/save-middleware' });
    world.__form.querySelector = () => element();
    if (ask.how === 'action') run('_leaveServer = () => {}');
    try {
        await opens[ask.what](which);
        if (ask.what.startsWith('bulk') && run('_bulkSelected.size') !== which.length) throw new Error('nothing was selected');
        sent.length = 0;
        if (!during.includes(ask.what)) run(ask.leave || HOST);
        const left = { size: run('_bulkSelected.size'), bar: byIdOrNew('bulkBar').style.display, server: run('_serverNow()') };
        await acting[ask.what](which);
        return { left, server: run('_serverNow()'), open: Object.fromEntries(['appModal', 'mwModal', 'serviceModal', 'tlsOptionsModal', 'pluginForm', 'csBanModal'].map(id => [id, byIdOrNew(id).classList.contains('open')])), raw: byIdOrNew('routeYamlPopout').style.display, text: run('_staticRawContent') };
    } finally {
        fakes.length = 0;
        after = null;
        run('_leaveServer = __leave; _confirmWith = __ask; _bulkSelected.clear(); if (_bulkMode) toggleBulkMode()');
    }
}
async function pageTurns(ask) {
    if (ask.what === 'question') {
        await onAgent();
        world.__answer = null;
        run(`__confirmWith({ message: 'sure?', okLabel: 'Delete' }).then(r => { __answer = r; }); ${HOST}`);
        await new Promise(r => setTimeout(r, 5));
        return { answer: world.__answer };
    }
    if (ask.what === 'late list') {
        await onAgent();
        world._lastRenderedApps = [];
        after = { path: '/api/agents/a1/routes', how: HOST };
        await run('__refreshRoutes()');
        return { shown: (world._lastRenderedApps || []).map(a => a.name) };
    }
    if (ask.what === 'late map') {
        await onAgent();
        after = { path: '/api/agents/a1/routes', how: HOST };
        await run('window.rmInvalidateData(); window.rmEnsureData(true)');
        return { shown: run('_rmAllRoutes.map(r => r.name)') };
    }
    if (ask.what === 'agents') {
        const apps = await onAgent();
        await opens['bulk on'](apps.slice(0, 1));
        agents(ask.names);
        const out = { size: run('_bulkSelected.size'), server: run('_serverNow()') };
        run('_bulkSelected.clear(); if (_bulkMode) toggleBulkMode()');
        return out;
    }
    if (ask.what === 'tooltip') {
        built.length = 0;
        const { shown } = await drawMap();
        const names = {};
        for (const node of shown) {
            if (!node.on.mouseenter) continue;
            node.on.mouseenter.call(node);
            const tip = built.find(el => el.className === 'rm-tooltip');
            const name = /rm-tooltip-name">([^<]*)</.exec(tip && tip.innerHTML || '');
            if (name) names[node.dataset.rmid] = name[1];
        }
        return { names };
    }
    world.__routes = ask.routes;
    world.__checks = { routes: ask.checks };
    run('_allFileExternalRoutes = __routes; _rhIngest(__checks)');
    const live = [{ name: 'web@file', provider: 'file', status: 'enabled', loadBalancer: { servers: [{ url: 'http://10.0.0.1:80' }] } }];
    fakes.push({ path: '/api/agents/proxy/a1/traefik/services', body: { http: live, tcp: live } }, { path: '/api/agents/proxy/a1/traefik/entrypoints', body: [] });
    await run('openFileExternalRouteDetail(0)');
    fakes.length = 0;
    return { html: byIdOrNew('detailContent').innerHTML };
}
const bulks = { 'bulk off': 'bulkDisable', 'bulk on': 'bulkEnable', 'bulk delete': 'bulkDelete' };

for await (const line of createInterface({ input: process.stdin })) {
    const ask = JSON.parse(line);
    sent.length = 0;
    run('__said.length = 0');
    let out = {};
    try {
        const apps = await list(ask.agent);
        sent.length = 0;
        from = ask.from || '';
        if (ask.act === 'list') out.apps = apps;
        else if (ask.act === 'map') out.nodes = await mapRoutes();
        else if (ask.act === 'switch') out.now = await switched(ask);
        else if (ask.act === 'turn') out.now = await pageTurns(ask);
        else if (ask.act === 'chip') out = { ...out, ...await chip(ask.from, ask.item) };
        else {
            const which = apps.filter(a => ask.rows.some(r => Object.entries(r).every(([k, v]) => (a[k] ?? (k === 'configFile' ? '' : undefined)) === v)));
            if (which.length !== ask.rows.length) throw new Error(`${which.length} of ${ask.rows.length} rows: ${JSON.stringify(ask.rows)} in ${JSON.stringify(apps.map(a => [a.id, a.protocol, a.enabled, a.configFile]))}`);
            sent.length = 0;
            if (bulks[ask.act]) await bulk(which, bulks[ask.act]);
            else await acts[ask.act](which[0], ask.to);
        }
    } catch (e) { out.error = String(e.stack || e); }
    process.stdout.write(JSON.stringify({ ...out, sent: [...sent], said: run('__said.slice()') }) + '\n');
}
