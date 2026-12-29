import vm from 'node:vm';
import { createInterface } from 'node:readline';

const base = process.argv[2];
const jar = new Map();
const sent = [];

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
    const reply = await fetch(base + path, { method: init.method || 'GET', headers, body, redirect: 'manual' });
    for (const line of reply.headers.getSetCookie()) { const [k, ...v] = line.split(';')[0].split('='); jar.set(k, v.join('=')); }
    if (sent.length && !sent.at(-1).status && sent.at(-1).path === path) sent.at(-1).status = reply.status;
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
        getBoundingClientRect: () => ({ left: 0, right: 0, top: 0, bottom: 0, width: 0, height: 0 }), querySelectorAll: () => [], querySelector: () => null, closest: () => null, contains: () => false, matches: () => false,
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
const store = () => { const m = new Map(); return { getItem: k => m.get(k) ?? null, setItem: (k, v) => m.set(k, String(v)), removeItem: k => m.delete(k), key: () => null, get length() { return m.size; } }; };
const document = new Proxy({
    documentElement: element(), body: element(), head: element(), title: '', readyState: 'complete', hidden: false, activeElement: null, cookie: '',
    getElementById: id => id === 'i18n-catalog' ? null : byIdOrNew(id),
    querySelector: sel => sel.startsWith('meta[name="csrf-token"]') ? { content: token } : sel.startsWith('.route-card') ? picks(sel)[0] || null : null,
    querySelectorAll: sel => sel.startsWith('.route-card') ? picks(sel) : [],
    createElement: () => element(), addEventListener() {}, removeEventListener() {},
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
run(`_confirmWith = async () => ({ ok: true, checked: false }); _notice = async text => { __said.push(String(text)); }; showToast = text => { __said.push(String(text)); }; refreshRoutes = () => {}; fetchNotifications = () => {}; _syncPopoutOpen = () => {}; __said = [];`);

async function list(agent) {
    run(`_activeAgent = ${agent ? JSON.stringify({ id: agent, name: agent }) : 'null'}`);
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
const edit = async (app, change) => {
    await press(card(app), 'handleEdit');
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
const bulk = async (apps, how) => {
    run('if (!_bulkMode) toggleBulkMode()');
    for (const app of apps) await press(card(app), 'toggleBulkSelect', 'onchange');
    await run(`${how}()`);
    run('if (_bulkMode) toggleBulkMode()');
};
const bulks = { 'bulk off': 'bulkDisable', 'bulk on': 'bulkEnable', 'bulk delete': 'bulkDelete' };

for await (const line of createInterface({ input: process.stdin })) {
    const ask = JSON.parse(line);
    sent.length = 0;
    run('__said.length = 0');
    let out = {};
    try {
        const apps = await list(ask.agent);
        if (ask.act === 'list') out.apps = apps;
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
