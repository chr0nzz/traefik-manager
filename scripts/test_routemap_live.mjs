import { readFileSync } from 'node:fs';
import { finderPrelude, i18nPrelude } from './i18n_test_prelude.mjs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const liveSrc = readFileSync(join(root, 'static', 'js', 'routemap-live.js'), 'utf8');
const coreSrc = readFileSync(join(root, 'static', 'js', 'core.js'), 'utf8');
const logsSrc = readFileSync(join(root, 'static', 'js', 'logs.js'), 'utf8');
const mapSrc = readFileSync(join(root, 'static', 'js', 'routemap.js'), 'utf8');

function slice(src, from, to, file) {
    const start = src.indexOf(from);
    const end = src.indexOf(to, start);
    if (start < 0 || end < 0) {
        console.error(`could not find ${from} in ${file}`);
        process.exit(1);
    }
    return src.slice(start, end);
}

const escSrc = slice(coreSrc, 'function _esc(', 'function _jsArg(', 'core.js');
const parseSrc = [
    slice(logsSrc, 'function _lgParseDur(', 'function parseLogLine(', 'logs.js'),
    slice(logsSrc, 'function parseLogLine(', 'const LG_MONTHS', 'logs.js'),
].join('\n');
const lgHelpers = `function _lgHostOnly(v) { return String(v || '').replace(/:\\d+$/, ''); }
function _fmtLogDuration(ns) { return ns ? Math.round(ns / 1e6) + 'ms' : '-'; }`;

let failed = 0;
function check(ok, label, got) {
    if (ok) return;
    failed++;
    console.error('FAIL ' + label + (got === undefined ? '' : ': ' + JSON.stringify(got)));
}

const parts = slice(mapSrc, 'function rmPartId(', 'const _rmEps = r =>', 'routemap.js');
const finder = finderPrelude() + parts;
const routeKey = new Function('window', finder + 'return routeKey;')({});
const window = {};
new Function('window', i18nPrelude() + finder + liveSrc)(window);
const core = window.RMLiveCore;
check(!!core, 'core is exported');

const routes = [
    { id: 'jellyfin', name: 'jellyfin', provider: 'file', entryPoints: ['websecure'], middlewares: ['crowdsec', 'compress'], service_name: 'jellyfin-service' },
    { id: 'grafana', name: 'grafana', provider: 'file', entryPoints: ['websecure'], middlewares: ['authelia'], service_name: 'grafana-service' },
    { id: 'whoami-docker', name: 'whoami@docker', provider: 'docker', entryPoints: ['web'], middlewares: [], service_name: 'whoami' },
];
const idx = core.routeIndex(routes);
check(core.resolve({ router: 'jellyfin@file' }, idx) === routes[0], 'router with provider resolves');
check(core.resolve({ router: 'jellyfin' }, idx) === routes[0], 'bare router name resolves');
check(core.resolve({ router: 'whoami@docker' }, idx) === routes[2], 'docker router resolves');
check(core.resolve({ router: 'nope@file' }, idx) === null, 'unknown router is not matched');
check(core.resolve({ router: '' }, idx) === null, 'empty router is not matched');
{
    const twin = (protocol, configFile, more) => ({ id: configFile + '::web', name: 'web', protocol, configFile, ...more });
    const mixed = core.routeIndex([twin('tcp', 'a.yml'), twin('http', 'a.yml'), twin('udp', 'b.yml'), twin('http', 'c.yml', { enabled: false })]);
    check(core.resolve({ router: 'web@file' }, mixed)?.protocol === 'http', 'a request belongs to the HTTP route of that name');
    const two = core.routeIndex([twin('http', 'a.yml'), twin('http', 'b.yml')]);
    check(core.resolve({ router: 'web@file' }, two) === null, 'a request that fits two routes belongs to none');
}

const e = (o) => Object.assign({ status: 200, origin: 200, serviceUrl: 'http://x', ep: 'websecure', ip: '1.2.3.4' }, o);
check(core.classify(e({ status: 403, origin: 0, serviceUrl: '' }), routes[0], true) === 'blocked', '403 from a banned address is blocked');
check(core.classify(e({ status: 403, origin: 0, serviceUrl: '' }), routes[0], false) === 'rejected', '403 before the backend without a ban is rejected');
check(core.classify(e({ status: 401, origin: 0, serviceUrl: '' }), routes[1], false) === 'rejected', '401 before the backend is rejected');
check(core.classify(e({ status: 403, origin: 403 }), routes[0], false) === 'ok', '403 from the backend is a normal answer');
check(core.classify(e({ status: 502, origin: 502 }), routes[0], false) === 'error', '502 is an error');
check(core.classify(e({}), null, false) === 'unmatched', 'no router is unmatched');
check(core.classify(e({ status: 429, origin: null, serviceUrl: '' }), routes[0], true) === 'blocked', '429 captcha from a banned address is blocked');

const noGroup = () => '';
check(JSON.stringify(core.hops(e({}), routes[0], 'ok', noGroup)) === JSON.stringify(['client:internet', 'ep:websecure', 'route:' + routeKey(routes[0]), 'mw:crowdsec', 'svc:jellyfin-service']), 'ok request travels to the service', core.hops(e({}), routes[0], 'ok', noGroup));
check(JSON.stringify(core.hops(e({}), routes[0], 'blocked', noGroup)) === JSON.stringify(['client:internet', 'ep:websecure', 'route:' + routeKey(routes[0]), 'mw:crowdsec']), 'blocked request stops at the bouncer');
check(JSON.stringify(core.hops(e({}), routes[1], 'rejected', noGroup)) === JSON.stringify(['client:internet', 'ep:websecure', 'route:' + routeKey(routes[1]), 'mw:authelia']), 'rejected request stops at the middleware');
check(JSON.stringify(core.hops(e({ ep: 'web' }), routes[2], 'ok', () => 'docker')) === JSON.stringify(['client:internet', 'ep:web', 'group:docker', 'svc:whoami']), 'grouped route goes through the group node');
check(JSON.stringify(core.hops(e({ ep: 'web' }), null, 'unmatched', noGroup)) === JSON.stringify(['client:internet', 'ep:web']), 'unmatched request stops at the entrypoint');
check(core.epOf(e({ ep: 'other' }), routes[0]) === 'websecure', 'an entrypoint the route does not use falls back to the route');

const seen = new Set();
check(core.fresh(['a', 'b'], seen).length === 2, 'first lines are new');
check(JSON.stringify(core.fresh(['a', 'b', 'c'], seen)) === JSON.stringify(['c']), 'seen lines are skipped');
check(core.fresh([null, 5, ''], seen).length === 0, 'non string lines are ignored');
const big = new Set();
core.fresh(Array.from({ length: 5000 }, (_, i) => 'l' + i), big);
check(big.size <= 4000, 'seen set stays bounded', big.size);
check(core.fresh(['l4999'], big).length === 0, 'the newest lines stay remembered');

const items = [...Array.from({ length: 100 }, () => ({ kind: 'ok' })), { kind: 'blocked' }, { kind: 'error' }];
const picked = core.pick(items, 10);
check(picked.length === 10, 'pick keeps to the budget', picked.length);
check(picked.some(i => i.kind === 'blocked') && picked.some(i => i.kind === 'error'), 'pick keeps blocked and errors');
check(core.pick(items.slice(0, 3), 10).length === 3, 'pick keeps everything under budget');

const sum = core.summarize([1, 2, 3, 4, 100].map((d, i) => ({ kind: i === 4 ? 'error' : 'ok', entry: { durMs: d, ip: i < 3 ? '9.9.9.9' : '8.8.8.8' } })));
check(sum.n === 5 && sum.err === 1, 'summary counts', sum);
check(sum.p50 === 3 && sum.p95 === 100, 'summary percentiles', sum);
check(sum.top[0][0] === '9.9.9.9' && sum.top[0][1] === 3, 'summary top clients', sum.top);
{
    const idx = core.routeIndex(routes), name = routes[0].name.includes('@') ? routes[0].name : routes[0].name + '@' + (routes[0].provider || 'file');
    const row = (router, entryPoint, pq, classic, more = {}) => ({ router, entryPoint, pq, classic, other: 0, without: 0, conflicted: 0, ...more });
    const data = { pq: 9, classic: 5, other: 1, without: 2, routers: [row(name, 'websecure', 3, 1), row('websecure-' + name, 'websecure', 1, 0, { conflicted: 1 }), row('nobody@file', 'websecure', 0, 2), row('<img src=x>', 'web', 5, 2)] };
    const of = (type, id) => { const c = core.postQuantum(data, idx, type, id, noGroup); return c && [c.pq, c.classic, c.conflicted]; };
    check(JSON.stringify(of('route', routeKey(routes[0]))) === '[4,1,1]', 'a route counts under both names Traefik gives it', of('route', routeKey(routes[0])));
    check(JSON.stringify(of('ep', 'websecure')) === '[4,3,1]', 'an entry point counts every router', of('ep', 'websecure'));
    check(JSON.stringify(of('client', 'internet')) === '[9,5,0]', 'all traffic counts what no router is known for', of('client', 'internet'));
    check(JSON.stringify(of('svc', 'jellyfin-service')) === '[4,1,1]', 'a service counts its routes', of('svc', 'jellyfin-service'));
    check(JSON.stringify(of('route', 'none')) === '[0,0,0]' && core.postQuantum(null, idx, 'client', 'x', noGroup) === null, 'nothing counted gives no share');
}
check(core.decisionId('42') === 42 && core.decisionId(7) === 7, 'numeric decision ids are kept');
check(core.decisionId('../x') === null && core.decisionId('1/2') === null && core.decisionId('-3') === null && core.decisionId('1.5') === null && core.decisionId('') === null, 'non numeric decision ids are refused');
check(core.isCrowdsecMw('crowdsec@file') && core.isCrowdsecMw('my-CrowdSec-bouncer') && !core.isCrowdsecMw('authelia'), 'bouncer detection');

const HOSTILE = '<img src=x onerror=alert(1)>';
const nodeCode = [
    escSrc,
    slice(mapSrc, 'function rmNode(', 'function _rmQualify(', 'routemap.js'),
    slice(mapSrc, 'function _rmNodeBody(', 'function _rmMeasure(', 'routemap.js'),
].join('\n');
const nodeHtml = new Function(`${i18nPrelude()}
    const _rmAllEps = { ['${'w'}eb']: { address: ':80' } };
    const _rmRouteHealth = () => 'up';
    const _rmSvcHealth = () => '';
    const window = {};
    ${finder}
    ${nodeCode}
    return _rmNodeHtml;`)();
const rendered = [
    nodeHtml('route', 'x', { route: { id: HOSTILE, name: HOSTILE, protocol: 'http' } }),
    nodeHtml('mw', HOSTILE, {}),
    nodeHtml('svc', HOSTILE, { target: HOSTILE }),
    nodeHtml('ep', HOSTILE, { proto: 'http' }),
    nodeHtml('group', HOSTILE, { label: HOSTILE, title: HOSTILE, count: 2 }),
].join('');
check(!rendered.includes('<img'), 'node html escapes hostile names', rendered.slice(0, 200));
check(nodeHtml('ep', 'web', { proto: 'http' }).includes('HTTP :80'), 'entrypoint shows protocol and port');

const els = {};
const el = (id) => els[id] || (els[id] = {
    id, innerHTML: '', textContent: '', dataset: {}, style: { setProperty() {}, removeProperty() {} }, scrollTop: 0,
    classList: { _s: new Set(id === 'tab-routemap' ? ['active'] : []), add(c) { this._s.add(c); }, remove(c) { this._s.delete(c); }, toggle(c, on) { on ? this._s.add(c) : this._s.delete(c); }, contains(c) { return this._s.has(c); } },
    addEventListener() {}, querySelector: () => null, querySelectorAll: () => [], getAttribute: () => null, setAttribute() {},
});
let tickFn = null;
const lines = [
    JSON.stringify({ ClientHost: HOSTILE, RequestMethod: 'GET', RequestPath: '/' + HOSTILE, DownstreamStatus: 200, OriginStatus: 200, RequestHost: 'a.example.com', RouterName: HOSTILE + '@file', ServiceName: 's', ServiceURL: 'http://x', Duration: 1000000, entryPointName: 'websecure', StartUTC: new Date().toISOString() }),
];
const hostileRoute = { id: HOSTILE, name: HOSTILE, provider: 'file', entryPoints: ['websecure'], middlewares: [HOSTILE], service_name: HOSTILE, rule: 'Host(`' + HOSTILE + '`)', target: HOSTILE, tls: true, certResolver: HOSTILE };
const sandbox = {
    window: { matchMedia: () => ({ matches: true }), _rmLiveApi: { graph: () => ({ hasNode: () => true }), allRoutes: () => [hostileRoute], eps: () => ({}), openPopup() {} } },
    document: { getElementById: el, querySelector: () => null, querySelectorAll: () => [], addEventListener() {}, readyState: 'complete', hidden: false, body: { style: {} }, documentElement: { classList: { add() {}, remove() {} } } },
    localStorage: { getItem: () => null, setItem() {} },
    setInterval: (fn) => { tickFn = fn; return 1; },
    setTimeout: () => 0, clearTimeout: () => {},
    agentFetch: async (url) => ({ ok: true, status: 200, json: async () => (url.includes('/logs') ? { lines } : { rows: [] }) }),
    CSS: { escape: (s) => s },
};
const run = new Function('window', 'document', 'localStorage', 'setInterval', 'agentFetch', 'CSS', 'setTimeout', 'clearTimeout',
    `${i18nPrelude()}${escSrc}${lgHelpers}${parseSrc}${finder}
     const _lgTime = (e) => Date.parse(e.date);
     const requestAnimationFrame = () => 0;
     ${liveSrc}
     return window;`);
const w = run(sandbox.window, sandbox.document, sandbox.localStorage, sandbox.setInterval, sandbox.agentFetch, sandbox.CSS, sandbox.setTimeout, sandbox.clearTimeout);
check(typeof tickFn === 'function', 'live loop is scheduled');
tickFn();
await new Promise((r) => setTimeout(r, 20));
check(w.rmLive.select('route', routeKey(hostileRoute)) === true, 'route node opens the side panel');
check(els.rmNodeDetailPanel.classList.contains('open'), 'the slide-in panel is opened');
check(!els.rmNodeDetailTitle.textContent.includes('<') || !els.rmNodeDetailTitle.innerHTML, 'title is set as text');
const panel = els.rmNodeDetailBody.innerHTML;
check(panel.includes('&lt;img'), 'hostile values are shown escaped', panel.slice(0, 300));
check(!panel.includes('<img'), 'side panel escapes hostile names, paths and ips', panel.slice(0, 400));
check(panel.includes('1') && panel.includes('requests'), 'side panel counts the request', panel.slice(0, 400));
check(w.rmLive.select('group', 'docker') === false, 'group nodes keep the popup');
w.rmLive.select('client', 'internet');
check(!els.rmNodeDetailBody.innerHTML.includes('<img'), 'client panel escapes top clients');
w.closeRmNodeDetail();
check(!els.rmNodeDetailPanel.classList.contains('open'), 'closeRmNodeDetail closes the panel');

if (failed) {
    console.error(failed + ' check(s) failed');
    process.exit(1);
}
console.log('routemap live: all checks passed');
