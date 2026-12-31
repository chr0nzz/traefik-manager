import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const logsSrc = readFileSync(join(root, 'static', 'js', 'logs.js'), 'utf8');
const coreSrc = readFileSync(join(root, 'static', 'js', 'core.js'), 'utf8');

let fails = 0;
const check = (label, cond, detail) => {
    console.log(`  ${cond ? 'ok  ' : 'FAIL'} ${label}${detail ? '  -> ' + detail : ''}`);
    if (!cond) fails++;
};

function fill(text, params) {
    return String(text).replace(/\{(\w+)\}/g, (m, k) => (params && k in params) ? (params[k] && params[k].__html !== undefined ? params[k].__html : String(params[k])) : m);
}

function makeEl(id) {
    const listeners = {};
    return {
        id, innerHTML: '', textContent: '', value: '', style: {}, children: [], title: '',
        classList: { set: new Set(), toggle(c, on) { if (on === undefined ? !this.set.has(c) : on) this.set.add(c); else this.set.delete(c); }, contains(c) { return this.set.has(c); }, add(c) { this.set.add(c); }, remove(c) { this.set.delete(c); } },
        addEventListener(type, fn) { listeners[type] = fn; },
        click() { listeners.click && listeners.click(); },
        replaceChildren(...kids) { this.children = kids; },
        querySelectorAll() { return []; },
        setAttribute() {}, getAttribute() { return null; },
    };
}

function harness(steps) {
    const els = {};
    const document = {
        getElementById(id) { return els[id] || (els[id] = makeEl(id)); },
        createElement() { return makeEl(''); },
        addEventListener() {},
        querySelectorAll() { return []; },
        hidden: false,
        activeElement: null,
    };
    const window = { TM_LOG_LINE_STEPS: steps };
    const ident = s => String(s);
    const env = {
        document, window,
        t: (s, p) => fill(s, p), th: (s, p) => fill(s, p), thc: (c, s, p) => fill(s, p),
        tc: (c, s, p) => fill(s, p), tmNumber: n => String(n), tmDate: d => String(d),
        classifyIp: () => 'public', revealBelowFold: () => {}, setDetailDockOpen: () => {},
        tn: (a, b, n, p) => fill(n === 1 ? a : b, p), thn: (a, b, n, p) => fill(n === 1 ? a : b, p),
        tmHtml: h => ({ __html: h }), tmDigits: ident, tmList: a => a.join(', '),
        tmPref: () => false, tmSetPref: () => {},
        _esc: s => String(s ?? '').replace(/[&<>"']/g, c => '&#' + c.charCodeAt(0) + ';'),
        _sdNum: n => String(n), tmTip: x => ' data-tip="' + String(JSON.stringify(x)).replace(/"/g, '&quot;') + '"', _sdShort: ident, _sdAgo: () => 'now', SD_SEP: ' · ',
        _geoEnabled: false, _geoAvailable: false, _geoCache: {},
        _geoCountryCounts: () => ({}), _geoPanelHtml: () => '', renderGeoMap: () => {},
        _flagEmoji: () => '', loadGeoStatus: async () => {}, geoLookup: async () => ({}),
        tabCacheHydrate: () => false, tabCachePut: () => {},
        agentFetch: async () => ({ ok: true, json: async () => ({ lines: [] }) }),
        _errText: async () => '', _netErrText: () => '', _emptyMountState: () => '',
        tlsCurveIsPq: c => /mlkem/i.test(String(c || '')),
        pctShort: (n, total) => String(Math.round((n / total) * 100)),
        pqShare: rows => { const tls = rows.filter(e => e.tlsCurve).length; const pq = rows.filter(e => /mlkem/i.test(String(e.tlsCurve || ''))).length; return { text: tls ? '50%' : '', tls, pq, classic: tls - pq, pct: tls ? Math.round((pq / tls) * 100) : null }; },
        closeOtherPanels: () => {}, switchTab: () => {}, getComputedStyle: () => ({}),
        setInterval: () => 0, clearInterval: () => {}, setTimeout: () => 0, clearTimeout: () => {},
    };
    const names = Object.keys(env);
    const exported = ['renderLogs', 'setLogLines', 'lgSetLineSteps', '_lgAutoInterval', '_lgPaintSteps', 'parseLogLine'];
    const body = logsSrc + `
return {
    ${exported.join(', ')},
    get steps() { return LG_LINE_STEPS; },
    get current() { return _currentLogLines; },
    load(lines) { _allLogLines = lines; _logParsed = lines.map(raw => ({ raw, e: parseLogLine(raw) })); _lgStamp = Date.now(); },
    setCurrent(n) { _currentLogLines = n; },
};`;
    const api = new Function(...names, body)(...names.map(n => env[n]));
    return { api, els };
}

function line(i) {
    return JSON.stringify({
        ClientAddr: `198.51.${(i >> 8) & 255}.${i & 255}:${40000 + (i % 20000)}`,
        DownstreamStatus: [200, 200, 304, 404, 500][i % 5],
        Duration: 100000 + i * 37,
        RequestHost: `app${i % 40}.example.com`,
        RequestMethod: 'GET',
        RequestPath: `/api/v1/items/${i}?page=${i % 9}`,
        RouterName: `app${i % 40}@file`,
        ServiceName: `app${i % 40}@file`,
        StartUTC: new Date(Date.UTC(2026, 11, 9, 5, 0, 0) + i * 30).toISOString(),
    });
}

console.log('line count buttons');
{
    const { api, els } = harness(undefined);
    check('defaults without a setting', JSON.stringify(api.steps) === '[100,200,500,1000]', JSON.stringify(api.steps));
    check('first step is the starting window', api.current === 100);
    api._lgPaintSteps();
    const kids = els.logLineSteps.children;
    check('four buttons', kids.length === 4);
    check('ids follow the values', kids.map(k => k.id).join() === 'log-100,log-200,log-500,log-1000');
    check('first button active', kids[0].className.includes('active-http') && !kids[1].className.includes('active-http'));
}
{
    const { api, els } = harness([50000, 5000, 25000, 10000]);
    check('saved steps are sorted', JSON.stringify(api.steps) === '[5000,10000,25000,50000]', JSON.stringify(api.steps));
    check('starts at the smallest step', api.current === 5000);
    api._lgPaintSteps();
    check('labels show the values', els.logLineSteps.children.map(k => k.textContent).join() === '5000,10000,25000,50000');
}
for (const bad of [[1, 2, 3], [0, 1, 2, 3], [1, 2, 3, 50001], [1, 1, 2, 3], ['a', 1, 2, 3], 'x', null]) {
    const { api } = harness(bad);
    check('bad steps fall back: ' + JSON.stringify(bad), JSON.stringify(api.steps) === '[100,200,500,1000]');
}
{
    const { api, els } = harness([100, 200, 500, 1000]);
    api.setCurrent(1000);
    api.lgSetLineSteps([5000, 10000, 25000, 50000]);
    check('a removed step moves to the new smallest', api.current === 5000);
    check('buttons repainted', els.logLineSteps.children.map(k => k.id).join() === 'log-5000,log-10000,log-25000,log-50000');
    api.lgSetLineSteps([100, 200, 5000, 10000]);
    check('a kept step stays selected', api.current === 5000);
}

console.log('auto refresh interval');
{
    const { api } = harness(undefined);
    const at = n => { api.setCurrent(n); return api._lgAutoInterval(); };
    check('100 lines: 10s', at(100) === 10000);
    check('500 lines: 30s', at(500) === 30000);
    check('5000 lines: 30s', at(5000) === 30000);
    check('10000 lines: 60s', at(10000) === 60000);
    check('50000 lines: 60s', at(50000) === 60000);
}

console.log('50000 lines');
{
    const { api, els } = harness([5000, 10000, 25000, 50000]);
    const lines = Array.from({ length: 50000 }, (_, i) => line(i));
    let began = Date.now();
    api.load(lines);
    const parseMs = Date.now() - began;
    began = Date.now();
    api.renderLogs();
    const renderMs = Date.now() - began;
    const html = els.logsContent.innerHTML;
    const rows = (html.match(/data-lg-i="/g) || []).length;
    console.log(`  parse ${parseMs} ms, render ${renderMs} ms, ${rows} rows, ${(html.length / 1024).toFixed(0)} KB of html`);
    check('rendered rows are capped', rows === 2000, String(rows));
    check('the cap is explained', html.includes('Showing the newest 2000 of 50000 lines'));
    check('the header counts every line', html.includes('50000 of 50000 lines'));
    check('stats see every line', els.logStats.innerHTML.includes('50000'));
    check('newest line is first', html.indexOf('/api/v1/items/49999') > 0 && html.indexOf('/api/v1/items/49999') < html.indexOf('/api/v1/items/49998'));
    check('render stays fast', renderMs < 5000, renderMs + ' ms');
}
{
    const { api, els } = harness(undefined);
    api.load(Array.from({ length: 1000 }, (_, i) => line(i)));
    api.renderLogs();
    const html = els.logsContent.innerHTML;
    check('1000 lines render every row', (html.match(/data-lg-i="/g) || []).length === 1000);
    check('no cap note under the cap', !html.includes('Showing the newest'));
}

console.log('geo lookup');
{
    const fn = 'async function geoLookup(' + coreSrc.split('\nasync function geoLookup(')[1].split('\n}\n')[0] + '\n}';
    const calls = [];
    const fetch = async (url, opts) => {
        const ips = JSON.parse(opts.body).ips;
        calls.push(ips.length);
        const results = {};
        ips.forEach(ip => { results[ip] = { country_code: 'CA' }; });
        return { json: async () => ({ results }) };
    };
    const lookup = new Function('fetch', '_csrfHeaders', '_geoEnabled', '_geoAvailable', '_geoCache', 'GEO_LOOKUP_BATCH',
        fn + '\nreturn geoLookup;')(fetch, () => ({}), true, true, {}, 5000);
    const ips = Array.from({ length: 50000 }, (_, i) => `198.51.${(i >> 8) & 255}.${i & 255}`);
    const began = Date.now();
    const out = await lookup(ips.concat(ips));
    console.log(`  ${calls.length} requests in ${Date.now() - began} ms`);
    check('repeated addresses are sent once', calls.reduce((a, b) => a + b, 0) === new Set(ips).size, String(calls.reduce((a, b) => a + b, 0)));
    check('requests are batched at 5000', calls.every(n => n <= 5000));
    check('every address resolved', Object.keys(out).length === new Set(ips).size);
}

if (fails) {
    console.error(`${fails} check(s) failed`);
    process.exit(1);
}
console.log('ok');
