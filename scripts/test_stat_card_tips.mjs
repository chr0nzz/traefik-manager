import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import vm from 'node:vm';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const read = name => readFileSync(join(root, 'static/js', name), 'utf8');
const fill = (text, p) => String(text).replace(/\{(\w+)\}/g, (m, k) => p && k in p ? p[k] : m);
let fails = 0;
const ok = (what, got, want) => {
    const same = JSON.stringify(got) === JSON.stringify(want);
    console.log(`  ${same ? 'ok  ' : 'FAIL'} ${what}${same ? '' : `: ${JSON.stringify(got)} instead of ${JSON.stringify(want)}`}`);
    if (!same) fails++;
};
const esc = s => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');
const plural = (one, many, n, p) => fill(n === 1 ? one : many, { n, ...p });
const box = {
    window: { addEventListener() {} }, document: { addEventListener() {}, getElementById: () => null, querySelector: () => null, querySelectorAll: () => [], documentElement: { classList: { contains: () => false } } },
    localStorage: { getItem: () => null, setItem() {} }, fetch: async () => { throw new Error('none'); }, _esc: esc,
    t: fill, th: fill, tc: (c, s, p) => fill(s, p), thc: (c, s, p) => fill(s, p), tn: plural, thn: plural,
    tmDigits: String, tmNumber: String, tmHtml: String, tmList: a => a.join(', '), setInterval() {}, setTimeout() {}, clearInterval() {}, clearTimeout() {},
};
const page = new Function(...Object.keys(box), read('tip.js') + '\n' + read('dashboard.js') + '\nreturn { obj: _sdObj, tip: _sdTip, cells: _sdCells, strip: _sdStrip, health: map => { _rhMap = map; } };')(...Object.values(box));
const tip = (raw, kind, ctx) => page.tip(page.obj(raw, kind, ctx));
const rows = x => Object.fromEntries(x.r);

const service = { name: 'api@file', status: 'enabled', usedBy: ['web@file'], loadBalancer: { servers: [{ url: 'http://a' }, { url: 'http://b' }] }, serverStatus: { 'http://a': 'UP', 'http://b': 'UP' } };
const checked = { ...service, loadBalancer: { ...service.loadBalancer, healthCheck: { path: '/health', interval: '30s' } } };

let x = tip(checked, 'service');
ok('a healthy service with a check', [x.k, x.s, x.h, x.p], ['up', 'Healthy, 2 of 2 backends up', 'api', 'file']);
ok('its check and its route', rows(x), { 'Health check': '/health, every 30s', 'Used by': 'web' });
ok('its backends', x.b, [['http://a', 'up', 'UP'], ['http://b', 'up', 'UP']]);

x = tip(service, 'service');
ok('without a check nothing is called up', [x.k, x.s, x.b], ['idle', 'No health check', [['http://a', 'idle', ''], ['http://b', 'idle', '']]]);
ok('and it says what that means', x.tipText, 'Traefik does not test this service and always sends requests to it.');

page.health({ web: { state: 'up', latency_ms: 12.4, at: Math.floor(Date.now() / 1000) } });
ok('the route check of TM is shown', rows(tip(service, 'service'))['Route check'], 'up · 12 ms · just now');
page.health({});

x = tip({ ...checked, serverStatus: { 'http://a': 'UP', 'http://b': 'DOWN' } }, 'service');
ok('a backend that is down comes first', [x.k, x.b[0], x.tipText], ['warn', ['http://b', 'down', 'DOWN'], '1 of 2 backends DOWN']);
x = tip({ ...checked, serverStatus: Object.fromEntries([1, 2, 3, 4, 5, 6].map(n => ['http://' + n, 'UP'])) }, 'service');
ok('a long list is cut', [x.b.length, x.tipMore], [4, '+2 more']);

x = tip({ name: 'web@docker', status: 'enabled', rule: 'Host(`a`)', service: 'api', using: ['websecure'], tls: { certResolver: 'le' }, middlewares: ['auth@file'] }, 'http');
ok('a router', [x.k, x.p, rows(x)], ['up', 'docker', { Rule: 'Host(`a`)', Service: 'api', 'Entry points': 'websecure', TLS: 'le', Middlewares: 'auth' }]);
x = tip({ name: 'bad@file', status: 'disabled', error: ['no service'], using: ['web'] }, 'http');
ok('a router with an error says it', [x.k, x.tipText], ['down', 'no service']);
ok('a middleware nobody uses', tip({ name: 'm@file', status: 'enabled', type: 'headers' }, 'middleware').k, 'idle');

const all = [service, checked, { ...checked, name: 'c@file' }].map(raw => page.obj(raw, 'service'));
const html = page.strip(page.cells(all), 'x');
ok('every dot has a pop-up', [(html.match(/<i class="sig-cell/g) || []).length, (html.match(/data-tip=/g) || []).length], [3, 3]);

const evil = '"><img src=x onerror=alert(1)>\'';
const out = page.strip(page.cells([page.obj({ ...checked, name: evil + '@file', usedBy: [evil], serverStatus: { [evil]: 'UP' } }, 'service')]), 'x');
ok('a hostile name stays text', [out.includes('<img'), (out.match(/</g) || []).length], [false, 4]);
ok('the pop-up is built without markup', /innerHTML|insertAdjacentHTML|outerHTML/.test(read('tip.js')), false);

{
    const heard = {}, listen = { addEventListener: (type, run) => { heard[type] = run; } }, list = () => { const has = new Set(); return { add: c => has.add(c), remove: c => has.delete(c), toggle() {}, contains: c => has.has(c) }; };
    const at = { left: 100, top: 200 }, shown = { classList: list(), style: { setProperty() {} }, dataset: {}, offsetWidth: 80, offsetHeight: 40, replaceChildren() {} };
    const dot = { dataset: { tip: '{"tipText":"x"}' }, title: '', isConnected: true, classList: list(), contains: () => false, getClientRects: () => [1], closest: q => q === '[data-tip]' ? dot : null, getBoundingClientRect: () => ({ ...at, width: 10, height: 18, right: at.left + 10, bottom: at.top + 18 }) };
    let due = null;
    const page = vm.createContext({ document: { ...listen, getElementById: () => shown, documentElement: { clientWidth: 800 }, createElement: () => ({ append() {} }), body: { append() {} } }, window: { innerHeight: 600, addEventListener: (type, run) => { heard[type] = run; } }, setTimeout: run => { due = run; }, clearTimeout: () => { due = null; }, setInterval: () => 1, clearInterval() {}, _esc: esc, console });
    vm.runInContext(read('tip.js'), page);
    const point = (type = 'mouse') => { at.top = 200; vm.runInContext('tmTipHide()', page); heard[type === 'touch' ? 'pointerdown' : 'pointerover']({ pointerType: type, target: dot, clientX: 105, clientY: 209 }); };
    const wait = () => { if (due) { due(); due = null; } }, scroll = by => { at.top -= by; heard.scroll(); }, on = () => shown.classList.contains('on');
    point(); scroll(1); wait(); ok('a tiny scroll does not cancel a pop-up that is about to appear', on(), true);
    for (let i = 0; i < 20; i++) scroll([1, -1, 2, -2][i % 4]);
    ok('small scrolls leave it', on(), true);
    scroll(0); ok('a list that scrolls elsewhere leaves it', on(), true);
    const top = shown.style.top; scroll(4); ok('it follows its dot', parseFloat(top) - parseFloat(shown.style.top), 4);
    scroll(4); ok('it stays while the pointer is on the dot', on(), true);
    scroll(4); ok('it closes when the dot left the pointer', on(), false);
    point(); scroll(200); wait(); ok('a real scroll cancels it before it appears', on(), false);
    point('touch'); wait(); scroll(3); ok('touch: a tiny scroll leaves it', on(), true);
    scroll(8); ok('touch: a real scroll closes it', on(), false);
}
console.log(fails ? `\n${fails} failed` : '\nall passed');
process.exit(fails ? 1 : 0);
