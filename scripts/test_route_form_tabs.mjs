import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const read = (...p) => readFileSync(join(root, ...p), 'utf8');
const templatePath = process.argv[2] || join(root, 'internal', 'pages', 'templates', 'modals', 'route_modal.html');

let failures = 0;
function check(label, got, want) {
    if (JSON.stringify(got) !== JSON.stringify(want)) {
        failures++;
        console.error(`FAIL ${label}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
    }
}

const VOID = new Set(['input', 'br', 'img', 'hr', 'meta', 'link', 'source', 'col', 'wbr']);
let byId = {};
let activeElement = null;

class El {
    constructor(tag, attrs) {
        this.tagName = tag.toUpperCase();
        this.attrs = attrs || {};
        this.children = [];
        this.parentElement = null;
        this.listeners = {};
        this.text = '';
        this.style = {};
        const style = this.attrs.style || '';
        const disp = /(?:^|;)\s*display\s*:\s*([^;]+)/.exec(style);
        if (disp) this.style.display = disp[1].trim();
        this.hidden = 'hidden' in this.attrs;
        this.disabled = 'disabled' in this.attrs;
        this.checked = 'checked' in this.attrs;
        this.classes = new Set((this.attrs.class || '').split(/\s+/).filter(Boolean));
        this.dataset = {};
        for (const [k, v] of Object.entries(this.attrs)) {
            if (k.startsWith('data-')) this.dataset[k.slice(5).replace(/-(\w)/g, (_, c) => c.toUpperCase())] = v;
        }
        this.tabIndex = this.attrs.tabindex !== undefined ? Number(this.attrs.tabindex) : 0;
        this._value = this.attrs.value;
        const el = this;
        this.classList = {
            contains: c => el.classes.has(c),
            add: c => el.classes.add(c),
            remove: c => el.classes.delete(c),
            toggle: (c, on) => { const want = on === undefined ? !el.classes.has(c) : !!on; if (want) el.classes.add(c); else el.classes.delete(c); return want; },
        };
    }
    get id() { return this.attrs.id || ''; }
    get name() { return this.attrs.name || ''; }
    get type() { return (this.attrs.type || (this.tagName === 'INPUT' ? 'text' : this.tagName.toLowerCase())).toLowerCase(); }
    get options() { return this.all().filter(e => e.tagName === 'OPTION'); }
    get value() {
        if (this.tagName === 'SELECT') {
            if (this._value !== undefined) return this._value;
            const opts = this.options;
            const sel = opts.find(o => 'selected' in o.attrs) || opts[0];
            return sel ? sel.value : '';
        }
        if (this.tagName === 'OPTION') return this.attrs.value !== undefined ? this.attrs.value : this.text.trim();
        if (this.tagName === 'TEXTAREA') return this._value !== undefined ? this._value : this.text.replace(/^\n/, '');
        return this._value !== undefined ? this._value : (this.type === 'checkbox' ? 'on' : '');
    }
    set value(v) {
        if (this.tagName === 'SELECT') this._value = this.options.some(o => o.value === v) ? v : '';
        else this._value = String(v);
    }
    getAttribute(k) { return this.attrs[k] === undefined ? null : this.attrs[k]; }
    setAttribute(k, v) { this.attrs[k] = String(v); }
    all() { const out = []; const walk = n => n.children.forEach(c => { out.push(c); walk(c); }); walk(this); return out; }
    matches(sel) {
        return sel.split(',').map(s => s.trim()).some(s => {
            if (s.startsWith('.')) return this.classes.has(s.slice(1));
            const attr = /^\[([\w-]+)\]$/.exec(s);
            if (attr) return attr[1] in this.attrs;
            return this.tagName === s.toUpperCase();
        });
    }
    querySelectorAll(sel) { return this.all().filter(e => e.matches(sel)); }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    contains(el) { for (let n = el; n; n = n.parentElement) if (n === this) return true; return false; }
    addEventListener(type, fn, capture) { (this.listeners[type] = this.listeners[type] || []).push({ fn, capture: !!capture }); }
    focus() { activeElement = this; }
}

function dispatch(target, type) {
    const event = { type, target, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; } };
    const path = [];
    for (let n = target; n; n = n.parentElement) path.push(n);
    for (const n of path.slice().reverse()) (n.listeners[type] || []).filter(l => l.capture).forEach(l => { event.currentTarget = n; l.fn(event); });
    if (type === 'invalid') return event;
    for (const n of path) (n.listeners[type] || []).filter(l => !l.capture).forEach(l => { event.currentTarget = n; l.fn(event); });
    return event;
}

function parse(html) {
    const clean = html.replace(/\{\{[\s\S]*?\}\}/g, 'x').replace(/\{%[\s\S]*?%\}/g, '').replace(/<!--[\s\S]*?-->/g, '');
    const top = new El('root');
    const stack = [top];
    const re = /<\/([a-zA-Z][\w-]*)\s*>|<([a-zA-Z][\w-]*)((?:\s+[\w:-]+(?:\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+))?)*)\s*\/?>|([^<]+)/g;
    let m;
    while ((m = re.exec(clean))) {
        if (m[1]) {
            const tag = m[1].toUpperCase();
            let i = stack.length - 1;
            while (i > 0 && stack[i].tagName !== tag) i--;
            if (i === 0) throw new Error('unbalanced </' + m[1] + '>');
            if (i !== stack.length - 1) throw new Error('unclosed <' + stack[stack.length - 1].tagName.toLowerCase() + ' id=' + stack[stack.length - 1].id + '> before </' + m[1] + '>');
            stack.length = i;
        } else if (m[2]) {
            const attrs = {};
            const ar = /([\w:-]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+)))?/g;
            let a;
            while ((a = ar.exec(m[3] || ''))) attrs[a[1].toLowerCase()] = a[2] ?? a[3] ?? a[4] ?? '';
            const el = new El(m[2], attrs);
            const parent = stack[stack.length - 1];
            el.parentElement = parent.tagName === 'ROOT' ? null : parent;
            parent.children.push(el);
            if (el.id) byId[el.id] = el;
            if (!VOID.has(m[2].toLowerCase()) && !m[0].endsWith('/>')) stack.push(el);
        } else if (m[4]) {
            stack[stack.length - 1].text += m[4];
        }
    }
    if (stack.length !== 1) throw new Error('unclosed <' + stack[stack.length - 1].tagName.toLowerCase() + '>');
    return top;
}

function formEntries(scope) {
    return scope.all().filter(e => ['INPUT', 'SELECT', 'TEXTAREA'].includes(e.tagName) && e.name && !e.disabled)
        .filter(e => !(['checkbox', 'radio'].includes(e.type) && !e.checked))
        .map(e => [e.name, e.value]);
}

const PINNED_HTTP_NAMES = ['subdomain', 'domains', 'httpRule', 'scheme', 'targetIp', 'targetPort', 'backendsJsonHttp', 'entryPoints', 'middlewares',
    'passHostHeader', 'insecureSkipVerify', 'backendServerName', 'routerReadTimeout', 'routerWriteTimeout', 'backendReadTimeout', 'backendWriteTimeout',
    'peerCertSans', 'stMinVersion', 'stMaxVersion', 'stCipherSuites', 'stCurvePreferences', 'headersPresetPresent', 'headersPresetEnabled',
    'headersPresetCustom', 'hp_hsts', 'hp_nosniff', 'hp_frameDeny', 'hp_referrer', 'streamingPresetPresent', 'streamingPresetEnabled',
    'tlsWildcardMain', 'tlsWildcardSans', 'certResolver', 'tlsOptionsProfile'];

let doc;
let version = '3.8.2';
const readTemplate = () => readFileSync(templatePath, 'utf8');
function loadTemplate() { byId = {}; activeElement = null; doc = parse(readTemplate()); api = build(); }

const core = read('static', 'js', 'core.js');
const routes = read('static', 'js', 'routes.js');
function grab(src, head, until) {
    const start = src.indexOf(head);
    if (start < 0) { console.error('could not find ' + head); process.exit(1); }
    if (until) {
        const end = src.indexOf(until, start);
        if (end < 0) { console.error('could not find ' + until); process.exit(1); }
        return src.slice(start, end);
    }
    return src.slice(start, src.indexOf('\n}\n', start) + 3);
}

const gateSrc = grab(core, 'async function _traefikVersionParts(') + grab(core, 'function _atLeast38(')
    + grab(core, 'function _atLeast37(', 'function _gate38(') + grab(core, 'function _gate38(');
const route38Src = routes.slice(routes.indexOf('const _ROUTE_38 = {'), routes.indexOf('\n}\n', routes.indexOf('async function _applyRoute38(')) + 3);
const tabsSrc = grab(routes, 'const _ROUTE_TABS = [', 'function _resetRouteForm()');
const manualSrc = grab(routes, 'const _SVC_MANUAL_IDS = {', 'function _svcRefSelect(');

const env = `
const document = { getElementById: id => byId()[id] || null, documentElement: dirEl, createElement: tag => mk(tag) };
const agentFetch = async () => { const v = version(); if (v === 'down') throw new Error('x'); return { ok: true, json: async () => ({ Version: v }) }; };
const t = (s, v) => String(s).replace(/\\{(\\w+)\\}/g, (_, k) => (v || {})[k]);
const MutationObserver = undefined;
let currentProto = 'http';
`;
const dirEl = { dir: '' };
const cfg = { agent: null, resolvers: [] };
const build = () => new Function('byId', 'version', 'dirEl', 'mk', 'cfg',
    env + 'let _activeAgent = cfg.agent; const availableCertResolvers = cfg.resolvers;\n'
    + gateSrc + route38Src + manualSrc + tabsSrc
    + '\nreturn { _applyRoute38, _routeTabsReset, _routeTabsLoaded, _routeTabsRefresh, _routeTabClick, _routeTabKey, _routeTabReveal, _SVC_MANUAL_IDS, open: () => _routeTabOpen, cfg };')(
    () => byId, () => version, dirEl, tag => new El(tag), cfg);
let api = build();

const TAB_IDS = ['routeTabTls', 'routeTabTimeouts', 'routeTabHeaders', 'routeTabCert'];
const TCP_TAB_IDS = ['tcpTabTls', 'tcpTabTimeouts', 'tcpTabProxy'];
const tabsState = () => TAB_IDS.map(id => {
    const tab = byId[id];
    if (tab.style.display === 'none') return 'hidden';
    return (tab.getAttribute('aria-disabled') === 'true' ? 'disabled' : 'on') + (tab.classList.contains('has-values') ? '+dot' : '');
});
const openPanels = () => [...doc.querySelectorAll('.route-tab-panel')].filter(p => !p.classList.contains('route-tab-off')).map(p => p.id);
const hintText = id => byId[id].querySelector('.route-tab-hint').textContent || '';

async function openForm(app, opts) {
    loadTemplate();
    const o = opts || {};
    version = o.version || '3.8.2';
    if (o.streamingHidden) byId.streamingPresetSection.style.display = 'none';
    if (o.headersHidden) byId.headersPresetSection.style.display = 'none';
    if (o.noTls) { byId.wildcardCheckboxRow.style.display = 'none'; byId.wildcardSection.style.display = 'none'; }
    else { byId.wildcardCheckboxRow.style.display = ''; byId.wildcardSection.style.display = ''; }
    if (o.refMode) api._SVC_MANUAL_IDS.http.forEach(id => { if (byId[id]) byId[id].style.display = 'none'; });
    const values = app || {};
    if (values.insecureSkipVerify) byId.insecureSkipVerify.checked = true;
    if (values.serverName) byId.backendServerName.value = values.serverName;
    if (values.hp) byId.hpEnabled.checked = true;
    if (values.streaming) byId.streamingEnabled.checked = true;
    if (values.wildcard) { byId.wildcardCheckbox.checked = true; byId.wildcardFields.style.display = ''; byId.tlsWildcardMain.value = 'example.com'; }
    if (values.tlsOptions) { byId.tlsOptionsProfileSelect.children.push(Object.assign(new El('option', { value: values.tlsOptions }))); byId.tlsOptionsProfileSelect.value = values.tlsOptions; }
    const applied = api._applyRoute38(app);
    const seq = api._routeTabsReset();
    await applied;
    api._routeTabsRefresh();
    api._routeTabsLoaded(seq, !!app);
}

Object.defineProperty(El.prototype, 'textContent', { get() { return this.text; }, set(v) { this.text = String(v); } });

loadTemplate();
const http = byId.httpSection;
const allPanelsOf = () => [...doc.querySelectorAll('.route-tab-panel')];
const strip = byId.routeTabs;
check('the tab strip is a tablist inside the HTTP section', [strip.getAttribute('role'), http.contains(strip)], ['tablist', true]);
const stripAt = strip.parentElement.children.indexOf(strip);
check('the tab strip comes right after Pass Host Header', strip.parentElement.children[stripAt - 1].contains(byId.passHostHeader), true);
check('one panel per tab, right after the strip, in tab order', strip.parentElement.children.slice(stripAt + 1).map(e => e.getAttribute('aria-labelledby')),
    ['routeTabTls', 'routeTabTimeouts', 'routeTabHeaders', 'routeTabCert']);
check('each tab controls its one panel', ['routeTabTls', 'routeTabTimeouts', 'routeTabHeaders', 'routeTabCert'].map(id => byId[id].getAttribute('aria-controls')),
    ['routePanelTls', 'routePanelTimeouts', 'routePanelHeaders', 'routePanelCert']);
check('Cert Resolver is in the Certificate tab', byId.routePanelCert.contains(byId.certResolver), true);
check('no form field sits in the tab strip', strip.querySelectorAll('input, select, textarea').length, 0);

const MAP = {
    routeTabTls: ['httpSkipVerifyRow', 'insecureSkipVerify', 'httpServerNameRow', 'backendServerName', 'peerCertSans', 'stMinVersion', 'stMaxVersion', 'stCipherSuites', 'stCurvePreferences', 'httpBackendTls', 'httpBackendCurves', 'stTlsWarn'],
    routeTabTimeouts: ['httpRouterTimeouts38', 'routerReadTimeout', 'routerWriteTimeout', 'httpBackend38', 'backendReadTimeout', 'backendWriteTimeout', 'streamingPresetSection', 'streamingEnabled'],
    routeTabHeaders: ['headersPresetSection', 'hpEnabled', 'hp_hsts', 'hp_referrer'],
    routeTabCert: ['wildcardCheckboxRow', 'wildcardFields', 'tlsWildcardMain', 'tlsWildcardSans', 'certResolver', 'wildcardSection', 'tlsOptionsProfileSelect'],
};
for (const [tabId, ids] of Object.entries(MAP)) {
    const tab = byId[tabId];
    check(tabId + ' is a tab', [tab.getAttribute('role'), tab.getAttribute('type')], ['tab', 'button']);
    const panels = tab.getAttribute('aria-controls').split(' ').map(id => byId[id]);
    check(tabId + ' controls real panels labelled by it', panels.map(p => p && [p.getAttribute('role'), p.getAttribute('aria-labelledby')]),
        panels.map(() => ['tabpanel', tabId]));
    for (const id of ids) check(id + ' sits in ' + tabId, panels.some(p => p.contains(byId[id])), true);
}
const allPanels = [...doc.querySelectorAll('.route-tab-panel')];
check('every panel belongs to a tab', allPanels.map(p => TAB_IDS.concat(TCP_TAB_IDS).includes(p.getAttribute('aria-labelledby'))), allPanels.map(() => true));
const afterStrip = strip.parentElement.children.slice(strip.parentElement.children.indexOf(strip) + 1);
check('everything after the strip in the HTTP section is in a panel', afterStrip.map(e => e.classList.contains('route-tab-panel')), afterStrip.map(() => true));
check('TCP has its own three tabs and UDP none', [byId.tcpSection, byId.udpSection].map(s => s.querySelectorAll('.route-tab').length), [3, 0]);
check('TCP tabs sit in their own strip', TCP_TAB_IDS.map(id => byId[id].parentElement.id), TCP_TAB_IDS.map(() => 'tcpRouteTabs'));
check('the 3.8 names box shares the timeouts gate', routes.includes("const _ROUTE_38_TWIN = { httpBackend38: 'httpBackendSans38' }"), true);

const byName = names => names.reduce((acc, n, i) => { (acc[n] = acc[n] || []).push(i); return acc; }, {});
const grouped = names => Object.fromEntries(Object.entries(byName(names)).map(([n, idx]) => [n, idx.length]).sort());
const httpNames = http.all().filter(e => ['INPUT', 'SELECT', 'TEXTAREA'].includes(e.tagName) && e.name).map(e => e.name);
check('HTTP sends the same field names, each as often as on dev', grouped(httpNames), grouped(PINNED_HTTP_NAMES));
const READ_BY_POSITION = ['entryPoints', 'targetIp', 'targetPort', 'domains'];
check('fields the server reads with getlist are in no tab', allPanelsOf().flatMap(p => p.all()).filter(e => READ_BY_POSITION.includes(e.name)).map(e => e.name), []);
check('the HTTP and TCP sections keep their order', [doc.all().indexOf(byId.httpSection) < doc.all().indexOf(byId.tcpSection), doc.all().indexOf(byId.tcpSection) < doc.all().indexOf(byId.udpSection)], [true, true]);
const allNamed = doc.all().filter(e => ['SELECT'].includes(e.tagName) && e.name === 'certResolver').map(e => e.id);
check('the HTTP resolver still comes before the TCP one, the server reads them by position', allNamed, ['certResolver', 'certResolverTcp']);

await openForm(null);
check('new route: no tab open', [api.open(), openPanels()], ['', []]);
check('new route: all tabs shown, no dots', tabsState(), ['on', 'on', 'on', 'on']);
check('new route: first tab takes focus', TAB_IDS.map(id => byId[id].tabIndex), [0, -1, -1, -1]);

await openForm({ serverName: 'b.example.com', wildcard: true });
check('edit: dots on the tabs with values', tabsState(), ['on+dot', 'on', 'on', 'on+dot']);
check('edit: opens the first tab with values', [api.open(), openPanels()], ['routeTabTls', ['routePanelTls']]);
check('edit: the open tab is selected', ['aria-selected', 'aria-expanded'].map(a => byId.routeTabTls.getAttribute(a)), ['true', 'true']);
check('edit: the open tab is active', [byId.routeTabTls.classList.contains('active-http'), byId.routeTabTimeouts.classList.contains('active-http')], [true, false]);

await openForm({ hp: true });
check('edit with only headers opens Headers', api.open(), 'routeTabHeaders');
await openForm({ backendReadTimeout: '30s' });
check('edit with a backend timeout opens Timeouts', [api.open(), tabsState()], ['routeTabTimeouts', ['on', 'on+dot', 'on', 'on']]);
await openForm({ tlsOptions: 'modern' });
check('edit with a TLS options profile opens Certificate', api.open(), 'routeTabCert');
await openForm({});
check('edit with nothing set opens nothing', [api.open(), openPanels()], ['', []]);

await openForm(null);
byId.routerReadTimeout.value = '10s';
dispatch(byId.routerReadTimeout, 'input');
check('typing a value adds a dot', tabsState()[1], 'on+dot');
byId.routerReadTimeout.value = '';
dispatch(byId.routerReadTimeout, 'input');
check('clearing it removes the dot', tabsState()[1], 'on');
byId.insecureSkipVerify.checked = true;
dispatch(byId.insecureSkipVerify, 'change');
check('ticking a box adds a dot', tabsState()[0], 'on+dot');
check('a dot does not open a tab on a new route', api.open(), '');
byId.stMinVersion.value = 'VersionTLS12';
dispatch(byId.stMinVersion, 'change');
byId.stMinVersion.value = '';
byId.insecureSkipVerify.checked = false;
dispatch(byId.stMinVersion, 'change');
check('choosing then clearing a TLS version leaves no dot', tabsState()[0], 'on');

api._routeTabClick(byId.routeTabTimeouts);
check('click opens a tab', [api.open(), openPanels()], ['routeTabTimeouts', ['routePanelTimeouts']]);
api._routeTabClick(byId.routeTabCert);
check('click another tab switches', openPanels(), ['routePanelCert']);
api._routeTabClick(byId.routeTabCert);
check('click the open tab collapses it', [api.open(), openPanels()], ['', []]);

api.cfg.resolvers.push('le');
await openForm(null);
byId.certResolver.children.push(new El('option', { value: 'le' }));
byId.certResolver.value = 'le';
api._routeTabsRefresh();
check('the default resolver is not a value', tabsState()[3], 'on');
byId.certResolver.value = '__disabled__';
dispatch(byId.certResolver, 'change');
check('No TLS when the default is a resolver shows a dot', tabsState()[3], 'on+dot');
api.cfg.resolvers.length = 0;

await openForm(null, { version: '3.6.9', streamingHidden: true });
check('3.6 with no streaming: Timeouts is disabled with a hint', [tabsState()[1], hintText('routeTabTimeouts')], ['disabled', 'Traefik 3.8+']);
api._routeTabClick(byId.routeTabTimeouts);
check('a disabled tab does not open', api.open(), '');
check('3.6: Backend TLS stays usable for skip verify and SNI', [tabsState()[0], hintText('routeTabTls')], ['on', '']);
await openForm(null, { version: '3.8.2', streamingHidden: true });
check('3.8: Timeouts is usable again', [tabsState()[1], hintText('routeTabTimeouts')], ['on', '']);
await openForm({ routerReadTimeout: '30s' }, { version: '3.6.9', streamingHidden: true });
check('3.6 with a saved router timeout: the field stays reachable', [tabsState()[1], api.open(), byId.routerReadTimeout.disabled],
    ['on+dot', 'routeTabTimeouts', false]);
await openForm({ peerCertSans: ['a.example.com'] }, { version: '3.7.0', streamingHidden: true });
check('3.7 with saved backend names: names and backend timeouts stay sendable', [byId.peerCertSans.disabled, byId.backendReadTimeout.disabled, tabsState()[0], api.open()],
    [false, false, 'on+dot', 'routeTabTls']);

await openForm(null, { refMode: true, streamingHidden: true, headersHidden: true, noTls: false });
check('service reference: Backend TLS hidden, Timeouts keeps router timeouts, Headers hidden', tabsState(), ['hidden', 'on', 'hidden', 'on']);
await openForm(null, { refMode: true, streamingHidden: true, version: '3.7.0' });
check('service reference on 3.7: Timeouts disabled with a hint', [tabsState()[1], hintText('routeTabTimeouts')], ['disabled', 'Traefik 3.8+']);
await openForm(null, { noTls: true });
check('No TLS: Certificate still shows the resolver', tabsState()[3], 'on');

await openForm(null);
api._routeTabClick(byId.routeTabTls);
byId.routeTabTls.focus();
api._routeTabsRefresh();
byId.httpSkipVerifyRow.style.display = 'none';
byId.httpServerNameRow.style.display = 'none';
byId.httpBackend38Row.style.display = 'none';
api._routeTabsRefresh();
check('an open tab that empties out closes and hides', [api.open(), tabsState()[0]], ['', 'hidden']);

await openForm(null);
const key = (el, k) => dispatch(el, 'keydown') && api._routeTabKey({ key: k, currentTarget: el, preventDefault() {} });
key(byId.routeTabTls, 'ArrowRight');
check('ArrowRight moves to the next tab', activeElement && activeElement.id, 'routeTabTimeouts');
key(byId.routeTabTimeouts, 'ArrowLeft');
check('ArrowLeft moves back', activeElement.id, 'routeTabTls');
key(byId.routeTabTls, 'ArrowLeft');
check('ArrowLeft wraps to the last tab', activeElement.id, 'routeTabCert');
key(byId.routeTabCert, 'Home');
check('Home goes to the first tab', activeElement.id, 'routeTabTls');
key(byId.routeTabTls, 'End');
check('End goes to the last tab', [activeElement.id, TAB_IDS.map(id => byId[id].tabIndex)], ['routeTabCert', [-1, -1, -1, 0]]);
byId.headersPresetSection.style.display = 'none';
api._routeTabsRefresh();
key(byId.routeTabTimeouts, 'ArrowRight');
check('arrows skip a hidden tab', activeElement.id, 'routeTabCert');
dirEl.dir = 'rtl';
key(byId.routeTabTls, 'ArrowLeft');
check('right to left: ArrowLeft moves forward', activeElement.id, 'routeTabTimeouts');
dirEl.dir = '';
check('arrows only move focus, they do not open', api.open(), '');

await openForm(null);
dispatch(byId.stMaxVersion, 'invalid');
check('an invalid field in a closed tab opens its tab', api.open(), 'routeTabTls');
api._routeTabClick(byId.routeTabTls);
api._routeTabReveal(byId.stMaxVersion);
check('reveal opens the tab holding a field', api.open(), 'routeTabTls');

await openForm({ serverName: 'b.example.com', routerReadTimeout: '5s', backendWriteTimeout: '9s', peerCertSans: ['x.example.com'],
    stMinVersion: 'VersionTLS12', stMaxVersion: 'VersionTLS13', stCipherSuites: ['TLS_AES_128_GCM_SHA256'], insecureSkipVerify: true, wildcard: true, hp: true });
byId.hp_hsts.checked = true;
const states = [''].concat(TAB_IDS);
const payloads = states.map(state => {
    while (api.open() !== state) {
        const target = state || api.open();
        api._routeTabClick(byId[target]);
    }
    return JSON.stringify(formEntries(byId.httpSection));
});
check('the payload is the same with every tab open or all closed', payloads.every(p => p === payloads[0]), true);
check('hidden tab fields are still sent', ['backendServerName', 'routerReadTimeout', 'peerCertSans', 'stMinVersion', 'tlsWildcardMain', 'certResolver']
    .map(n => JSON.parse(payloads[0]).some(([k]) => k === n)), [true, true, true, true, true, true]);

const ESC = read('internal', 'pages', 'templates', 'modals', 'route_modal.html');
const stripHtml = ESC.slice(ESC.indexOf('id="routeTabs"'), ESC.indexOf('id="routePanelTls"'));
check('tab labels go through the translator', (stripHtml.match(/\{\{tp? "/g) || []).length >= 5, true);
check('the tab strip uses no new inline script', /<script|javascript:/i.test(stripHtml), false);
check('tab handlers are the two named functions', [...new Set([...stripHtml.matchAll(/\son([a-z]+)="([^"(]+)/g)].map(m => m[1] + ':' + m[2]))].sort(),
    ['click:_routeTabClick', 'keydown:_routeTabKey']);
check('the tab code writes no HTML', /innerHTML|insertAdjacentHTML|outerHTML/.test(tabsSrc), false);

if (failures) { console.error(failures + ' check(s) failed'); process.exit(1); }
console.log('route form tabs: all checks passed');
