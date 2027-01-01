import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const grab = (file, head, end = '\n}\n') => {
    const src = readFileSync(join(root, 'static', 'js', file), 'utf8');
    const start = src.indexOf(head);
    if (start < 0) throw new Error(`${head} not found in ${file}`);
    return src.slice(start, src.indexOf(end, start) + end.length);
};

let fails = 0;
const check = (ok, label, got) => { if (!ok) { fails++; console.error('FAIL', label, JSON.stringify(got)); } };

const fields = {};
const field = (id, value, tag = 'TEXTAREA', options = []) => {
    fields[id] = { id, value, tagName: tag, disabled: false, options: options.map(v => ({ value: v })), events: [],
        dispatchEvent(e) { this.events.push(e.type); } };
    return fields[id];
};
let asked = 0;
let answer = true;
const buttons = [{ disabled: false }, { disabled: false }], note = { textContent: '' };
const bar = {
    dataset: { pqMin: 'min', pqMax: 'max', pqCurves: 'curves', pqWho: 'clients' },
    innerHTML: '',
    querySelector: q => (q === '.pq-bar-note' ? note : { innerHTML: '' }),
    querySelectorAll: () => buttons,
};
const HYBRIDS = ['X25519MLKEM768', 'SecP256r1MLKEM768', 'SecP384r1MLKEM1024'];
const CLASSIC = ['X25519', 'x25519', 'CurveP256', 'secp256r1'];
const server = (version, accepted, more = {}) => ({ ok: true, version, known: true, accepted, strict: accepted, classic: CLASSIC,
    default: true, warns: false, logsCurve: false, newer: false, ...more });
let curvesAnswer = null, curvesAsked = '';
const ctx = {
    document: { getElementById: id => fields[id] || null, querySelectorAll: () => [bar] },
    Event: class { constructor(type) { this.type = type; } },
    t: (s, v) => s.replace(/\{(\w+)\}/g, (_m, k) => (v || {})[k]), th: s => s, tmList: l => l.join(', '), tmDigits: String, pqRefreshAll: () => pq.pqRefresh(bar), _activeAgent: null, encodeURIComponent,
    fetch: async url => { curvesAsked = url; if (!curvesAnswer) throw new Error('x'); return { ok: true, json: async () => curvesAnswer }; }, tc: (_c, s) => s, thc: (_c, s) => s,
    _esc: s => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;'),
    _confirm: async () => { asked++; return answer; },
};
vm.createContext(ctx);
const head = ["let _pqSupport", "function _pqServer(", "function pqSupport(", "async function pqLoad(", "function _pqNames(", "function pqNotAccepted(", "function tlsCurveIsPq(",
    "function pqShare(", "function pqShareOf(", "function pctOf(", "function pctLessThanOne(", "function pctText(", "function pctShort(", "function pqClass(", "function _pqDefaultText(", "function pqBadge(", "function _pqNote(", "function _pqField(", "function pqRefresh(", "function _pqTouch(", "function _pqSetSelect(", "async function pqPreset("];
for (const h of head) vm.runInContext(grab('core.js', h, h.startsWith('let') ? ';\n' : '\n}\n'), ctx);
vm.runInContext('this.api = { tlsCurveIsPq, pqShare, pqShareOf, pctShort, pqClass, pqBadge, pqPreset, pqRefresh, pqLoad, pqNotAccepted };', ctx);
const pq = ctx.api;

check(pq.pqClass('', []) === 'default', 'no curves is the Traefik default', pq.pqClass('', []));
check(pq.pqClass('', 'X25519\nCurveP256') === 'classic', 'classic curves only', '');
check(pq.pqClass('', ['X25519MLKEM768', 'X25519']) === 'preferred', 'mixed is preferred', '');
check(pq.pqClass('VersionTLS13', ['X25519MLKEM768', 'SecP256r1MLKEM768']) === 'strict', 'hybrids only is strict', '');
check(pq.pqClass('', 'x25519mlkem768') === 'strict', 'lower case names count', '');


const share = pq.pqShare([{ tlsCurve: 'X25519MLKEM768' }, { tlsCurve: 'X25519' }, { tlsCurve: '' }, {}, { tlsCurve: 'SecP384r1MLKEM1024' }]);
check(share.tls === 3 && share.pq === 2 && share.classic === 1 && share.pct === 67, 'share counts only TLS requests', share);
const shareText = (pqN, classic) => pq.pqShareOf({ pq: pqN, classic }).text;
check(shareText(9999, 1) === '99%' && shareText(1, 999) === 'less than 1%' && shareText(1, 99) === '1%' && shareText(5, 0) === '100%' && shareText(0, 5) === '0%' && shareText(0, 0) === '', 'one request is never rounded away',
    [shareText(9999, 1), shareText(1, 999), shareText(1, 99), shareText(5, 0), shareText(0, 5), shareText(0, 0)]);
check(pq.pctShort(1, 1000) === '<1' && pq.pctShort(0, 10) === '0' && pq.pctShort(999, 1000) === '99' && pq.pctShort(10, 10) === '100', 'rows of a list too', pq.pctShort(1, 1000));
check(pq.pqShareOf({ pq: 5, other: 1 }).pct === 83, 'an unknown key exchange is not post-quantum', pq.pqShareOf({ pq: 5, other: 1 }));
check(pq.pqShare([]).pct === null, 'no TLS requests gives no percentage', pq.pqShare([]));

const badge = pq.pqBadge('classic');
check(badge.includes('tm-pq-classic') && !badge.includes('<script'), 'badge markup', badge);
check(pq.pqBadge('"><img src=x onerror=alert(1)>') === '', 'an unknown class renders nothing', pq.pqBadge('"><img>'));

const run = async () => {
    field('min', 'VersionTLS12', 'SELECT', ['', 'VersionTLS12', 'VersionTLS13']);
    field('max', 'VersionTLS12', 'SELECT', ['', 'VersionTLS12', 'VersionTLS13']);
    field('curves', 'X25519');
    const btn = { closest: () => bar };
    const load = async answer => { curvesAnswer = answer; await pq.pqLoad(); };

    pq.pqRefresh(bar);
    check(buttons[1].disabled && !buttons[0].disabled, 'strict waits for the answer of the server', buttons);
    await load(null);
    check(buttons[1].disabled && note.textContent.includes('not known'), 'an unknown version offers no strict preset and says why', note);
    check(pq.pqClass('', 'MLKEM1024') === 'strict', 'and refuses no name', '');
    await pq.pqPreset(btn, 'strict');
    check(asked === 0 && fields.curves.value === 'X25519', 'strict does nothing without a known version', fields.curves.value);
    await load(server('3.3.7', [], { default: false }));
    check(buttons[0].disabled && buttons[1].disabled && note.textContent.includes('3.3.7 has no post-quantum'), 'Traefik without post-quantum', note);
    check(pq.pqBadge('default').includes('offers no post-quantum ones by default'), 'the default badge says so', pq.pqBadge('default'));
    await load(server('3.4.5', []));
    check(!buttons[0].disabled && buttons[1].disabled && note.textContent.includes('accepts no post-quantum names'), 'Traefik 3.4', note);
    await load(server('3.5.6', ['X25519MLKEM768']));
    check(!buttons[1].disabled && note.textContent.endsWith('3.5.6 accepts: X25519MLKEM768'), 'Traefik 3.5', note);
    check(pq.pqClass('', HYBRIDS) === 'refused', 'a profile Traefik does not accept', pq.pqClass('', HYBRIDS));
    check(pq.pqBadge('refused', '', HYBRIDS).includes('3.5.6 does not accept SecP256r1MLKEM768, SecP384r1MLKEM1024'), 'its badge names them', pq.pqBadge('refused', '', HYBRIDS));
    check(pq.pqBadge('refused', '', ['"><img src=x>']).includes('&lt;img'), 'a hostile name is escaped', '');
    check(pq.pqClass('', 'x25519mlkem768\nsecp256r1') === 'preferred', 'lower case spellings are accepted', '');
    await pq.pqPreset(btn, 'strict');
    check(fields.curves.value === 'X25519MLKEM768', 'strict writes only what this version accepts', fields.curves.value);
    field('min', 'VersionTLS12', 'SELECT', ['', 'VersionTLS12', 'VersionTLS13']);
    field('max', 'VersionTLS12', 'SELECT', ['', 'VersionTLS12', 'VersionTLS13']);
    field('curves', 'X25519');
    asked = 0;
    await load(server('3.8.3', [...HYBRIDS, 'MLKEM1024'], { warns: true }));
    check(pq.pqClass('', 'nonsense') === 'refused' && pq.pqClass('', 'MLKEM1024') === 'strict', 'names on 3.8.3', '');
    check(pq.pqBadge('classic').includes('3.8.3 logs a warning'), 'the warning is named where Traefik writes it', pq.pqBadge('classic'));
    await load(server('3.9.0', [...HYBRIDS, 'MLKEM1024'], { newer: true }));
    check(pq.pqClass('', 'NewCurve') === 'classic', 'a newer Traefik may know more names', pq.pqClass('', 'NewCurve'));
    ctx._activeAgent = { id: 'a/1' };
    check(pq.pqNotAccepted('nonsense').length === 0, 'the answer of one server is not used for another', '');
    await load(server('3.8.3', [...HYBRIDS, 'MLKEM1024']));
    check(curvesAsked === '/api/traefik/curves?server=a%2F1', 'the agent on screen is asked about', curvesAsked);

    answer = false;
    await pq.pqPreset(btn, 'strict');
    check(asked === 1 && fields.curves.value === 'X25519' && fields.min.value === 'VersionTLS12', 'a declined strict preset changes nothing', fields);

    answer = true;
    await pq.pqPreset(btn, 'strict');
    check(fields.min.value === 'VersionTLS13', 'strict sets TLS 1.3', fields.min.value);
    check(fields.max.value === '', 'strict clears a maximum below TLS 1.3', fields.max.value);
    check(fields.curves.value === [...HYBRIDS, 'MLKEM1024'].join('\n'), 'strict lists every post-quantum name of this Traefik', fields.curves.value);
    check(fields.curves.events.includes('input'), 'strict fires input so warnings update', fields.curves.events);

    await pq.pqPreset(btn, 'compatible');
    check(fields.curves.value === '' && asked === 2, 'compatible removes curves without asking', fields.curves.value);
    check(fields.min.value === 'VersionTLS13', 'compatible leaves the versions alone', fields.min.value);

    fields.curves.disabled = true;
    fields.curves.value = 'X25519';
    await pq.pqPreset(btn, 'compatible');
    check(fields.curves.value === 'X25519', 'a disabled field is never changed', fields.curves.value);

    const lctx = { tlsCurveIsPq: pq.tlsCurveIsPq, _lgStatusMatch: () => true, _lgPattern: s => s, classifyIp: () => '',
        _lgProvider: () => '', _lgHeldOpen: () => false, _lgDurBand: () => '' };
    vm.createContext(lctx);
    vm.runInContext(grab('logs.js', 'function _lgFacetHit('), lctx);
    const hit = (v, curve) => lctx._lgFacetHit('pq', v, { tlsCurve: curve });
    check(hit('pq', 'X25519MLKEM768') && !hit('pq', 'X25519') && !hit('pq', ''), 'pq filter', '');
    check(hit('classic', 'X25519') && !hit('classic', 'X25519MLKEM768') && !hit('classic', ''), 'classic filter ignores plain HTTP', '');

    const store = {};
    const dctx = { LG_LINE_STEPS: [100, 200, 500, 5000], tmPref: k => store[k] };
    vm.createContext(dctx);
    vm.runInContext(grab('dashboard.js', 'function _sdPqSteps('), dctx);
    vm.runInContext(grab('dashboard.js', 'function _sdPqLines('), dctx);
    vm.runInContext('this.lines = _sdPqLines;', dctx);
    check(dctx.lines() === 0, 'the card starts with the whole log', dctx.lines());
    store.pqLines = 200;
    check(dctx.lines() === 200, 'a saved step is used', dctx.lines());
    store.pqWhole = true;
    check(dctx.lines() === 0, 'All wins over an older step', dctx.lines());
    store.pqWhole = false;
    store.pqLines = 999999;
    check(dctx.lines() === 0, 'a saved value that is not a step falls back to the whole log', dctx.lines());
    store.pqLines = '1e3';
    check(dctx.lines() === 0, 'a tampered value falls back', dctx.lines());

{
    const grid = { card: '', querySelector: () => (grid.card ? { remove() { grid.card = ''; } } : null), insertAdjacentHTML(_at, html) { grid.card = html; } };
    const store = {}, prefs = {}, asked = [];
    let reply = null, agent = null, offline = false;
    const esc = s => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
    const count = (more = {}) => ({ ok: true, known: true, reason: '', source: 'log', whole: true, from: '2027-01-15T08:00:00Z', to: '2027-01-15T09:00:00Z', lines: 10, broken: 0, pq: 0, classic: 0, other: 0, without: 0, routers: [], curves: [], ...more });
    const say = (s, v) => String(s).replace(/\{(\w+)\}/g, (_m, k) => (v || {})[k]);
    const sayH = (s, v) => String(s).replace(/\{(\w+)\}/g, (_m, k) => { const x = (v || {})[k]; return x && x.html ? x.html : esc(x); });
    const c = vm.createContext({
        document: { getElementById: () => grid }, Date, Promise, Map,
        t: say, th: sayH, tc: (_c, s) => s, thc: (_c, s) => s, tn: (_o, m, _n, v) => say(m, v), tmHtml: html => ({ html }), tmDigits: String, tmNumber: String, tmDate: d => 'D' + d, tmList: l => l.join(', '),
        _esc: esc, _sdNum: String, _sdFlag: f => `[${f.n} ${f.label}|${esc(f.tip)}]`, SD_SEP: ' ', tlsCurveIsPq: pq.tlsCurveIsPq,
        tmPref: k => prefs[k], tmSetPref: (k, v) => { prefs[k] = v; }, LG_LINE_STEPS: [100, 1000],
        tabCacheGet: k => store[k + agent] || null, tabCachePut: (k, v) => { store[k + agent] = JSON.parse(JSON.stringify(v)); },
        _serverOffline: () => offline, _pqServer: () => agent || '', agentFetch: url => { asked.push(url); return reply(); },
    });
    const core = readFileSync(join(root, 'static', 'js', 'core.js'), 'utf8'), src = readFileSync(join(root, 'static', 'js', 'dashboard.js'), 'utf8');
    vm.runInContext(core.slice(core.indexOf('function pqShare('), core.indexOf('function pqClass(')), c);
    vm.runInContext(src.slice(src.indexOf('function _sdPqSteps('), src.indexOf('function _sdGo(')), c);
    let strictNow = false;
    c.pqDefaultStrict = () => strictNow;
    const reads = more => { reply = async () => ({ ok: true, json: async () => count(more) }); };
    const again = async next => { next(); vm.runInContext('_pqLog.forEach(k => { k.at = 1; })', c); await vm.runInContext('_sdPqLoad()', c); return grid.card; };

    check(await again(() => reads({ known: false, reason: 'no_tls' })) === '', 'no card on an install that never had a TLS request', grid.card);
    check((await again(() => reads({ pq: 3, classic: 1 }))).includes('>75%<') && grid.card.includes('[1 without post-quantum|'), 'a count brings the card', grid.card);
    check(grid.card.includes('since D2027-01-15T08:00:00Z') && grid.card.includes('Rotated files are not counted'), 'the card names its period', grid.card);
    check(asked.every(u => u === '/api/logs/pq'), 'the whole log is asked for', asked);
    await vm.runInContext('_sdPqLoad(); _sdPqLoad()', c);
    check(asked.length === 2, 'a fresh count is not asked for again', asked);
    strictNow = true;
    check((await again(() => reads({ pq: 3, classic: 0 }))).includes('Refused devices are not in the log'), 'a server that takes only post-quantum says what its numbers leave out', grid.card);
    strictNow = false;
    check(!(await again(() => reads({ pq: 3, classic: 1 }))).includes('Refused devices'), 'and only then', grid.card);
    for (const [reason, text] of [['no_tls', 'No TLS request in this window.'], ['no_requests', 'No request in the access log yet.'], ['not_json', '<code>accessLog.format: json</code>'], ['too_old', 'Traefik 3.7.16 does not log'],
        ['no_field', '<code>accessLog.fields</code>'], ['no_path', 'cannot be found'], ['unreadable', 'cannot be read']]) {
        const card = await again(() => reads({ known: false, reason, version: '3.7.16' }));
        check(card.includes(text) && card.includes('>-<') && !card.includes('%<'), `${reason} has its reason and no percentage`, card);
    }
    check(grid.card.includes('data-sd="pqlines=100"') && grid.card.includes('data-sd="pqlines=all" aria-pressed="true"'), 'with the choice of lines', grid.card);
    const strange = await again(() => reads({ pq: 1, other: 2, curves: [{ name: '"><img src=x onerror=alert(1)>', n: 2, pq: false, known: false }] }));
    check(strange.includes('[2 not recognized|') && !strange.includes('<img') && !strange.includes('all post-quantum'), 'an unknown key exchange is named, escaped and not counted as post-quantum', strange);
    check((await again(() => reads({ pq: 2, source: 'lines', whole: false, lines: 9, broken: 1 }))).includes('last 10 log lines') && grid.card.includes('This agent is older'), 'an older agent shows its lines', grid.card);
    await again(() => reads({ pq: 1 }));
    for (const [what, fail] of [['an error', () => { reply = async () => ({ ok: false, json: async () => ({ error: 'busy' }) }); }],
        ['an answer that is no JSON', () => { reply = async () => ({ ok: true, json: async () => { throw new Error('x'); } }); }],
        ['a lost connection', () => { reply = async () => { throw new Error('x'); }; }]]) {
        check((await again(fail)).includes('100%'), `the card stays after ${what}`, grid.card);
        grid.card = '';
        await vm.runInContext('_sdPqPaint()', c);
        check(grid.card.includes('100%'), `and when it is drawn again after ${what}`, grid.card);
    }
    check((await again(() => { reply = async () => ({ ok: false, json: async () => ({ code: 'agent_unreachable', error: 'x' }) }); })) === '', 'an agent that is gone takes its card with it', grid.card);
    await again(() => reads({ pq: 1 }));
    vm.runInContext('_pqLog.clear()', c);
    offline = true;
    vm.runInContext('_sdPqPaint()', c);
    check(grid.card === '', 'an agent known to be offline shows no kept count', grid.card);
    offline = false;
    await again(() => reads({ known: false, reason: 'no_tls' }));
    grid.card = '';
    vm.runInContext('_pqLog.clear(); _sdPqPaint()', c);
    check(grid.card.includes('No TLS request in this window.'), 'the card is there after a reload', grid.card);
    reads({ classic: 4 });
    vm.runInContext("_sdPqSetLines('100')", c);
    await vm.runInContext('_sdPqLoad()', c);
    check(asked.at(-1) === '/api/logs/pq?lines=100' && prefs.pqLines === 100 && prefs.pqWhole === false && grid.card.includes('>0%<'), 'a picked number counts the last lines', [asked.at(-1), prefs, grid.card]);
    vm.runInContext("_sdPqSetLines('all')", c);
    check(prefs.pqWhole === true && prefs.pqLines === 100, 'All is saved next to the number', prefs);
    agent = 'a1';
    grid.card = '';
    vm.runInContext('_sdPqPaint()', c);
    check(grid.card === '', 'the count of one server is not shown for another', grid.card);
}

{
    const say = (x, v) => String(x).replace(/\{(\w+)\}/g, (_m, k) => (v || {})[k]);
    const esc = x => String(x).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
    const core = readFileSync(join(root, 'static', 'js', 'core.js'), 'utf8');
    let asked = 0, answer = null;
    const el = { innerHTML: '' };
    const c = vm.createContext({
        window: {}, Map, Set, Date, Promise, encodeURIComponent, APP_DATA: [], _currentDetailApp: null, document: { getElementById: id => (id === 'detailPqSeen' ? el : null) },
        t: say, th: (x, v) => esc(say(x, v)), tc: (_c, x) => x, tn: (one, many, n, v) => say(n === 1 ? one : many, v), tmHtml: x => x, tmNumber: String, tmDigits: String, tmDate: d => 'D' + d, tmList: l => l.join(', '), _esc: esc, SD_SEP: ' - ', _sdNum: String,
        _pqServer: () => '', agentFetch: async () => { asked++; if (!answer) throw new Error('x'); return { ok: true, json: async () => answer }; }, tlsCurveIsPq: pq.tlsCurveIsPq,
    });
    vm.runInContext(core.slice(core.indexOf('function _serverNow('), core.indexOf('function showRoutesNamed(')), c);
    vm.runInContext(core.slice(core.indexOf('function pqShare('), core.indexOf('function pqClass(')), c);
    vm.runInContext(grab('routes.js', 'function _routeSeenPlain('), c);
    vm.runInContext(grab('routes.js', 'function _routeSeenHtml('), c);
    vm.runInContext(grab('routes.js', 'function _routeSeenLoad('), c);
    vm.runInContext(grab('routes.js', 'function _routeTlsOn('), c);
    vm.runInContext(grab('dashboard.js', 'function _sdEpSeenHtml('), c);
    const row = (router, entryPoint, more) => ({ router, entryPoint, pq: 0, classic: 0, other: 0, without: 0, conflicted: 0, ...more });
    const count = (routers, more = {}) => ({ ok: true, known: true, reason: '', source: 'log', whole: true, from: 'F', lines: 9, broken: 0, pq: 1, classic: 0, other: 0, without: 0, rest: {}, curves: [], routers, ...more });
    const route = (name, more = {}) => ({ id: name, name, protocol: 'http', enabled: true, tls: true, configFile: 'a.yml', ...more });
    const seen = (app, d, protocol = 'http', live = null, done = true) => c._routeSeenHtml(app, protocol, live, d, done);
    const pool = [route('web'), route('all'), route('old'), route('mix'), route('twin', { configFile: 'a.yml' }), route('twin', { configFile: 'b.yml' }), route('web', { protocol: 'tcp' }), route('web', { provider: 'docker', liveName: 'web@docker' }), route('websecure-x'), route('x')];
    c.window._lastRenderedApps = pool;
    const d = count([row('all@file', 'websecure', { pq: 7 }), row('old@file', 'websecure', { classic: 1 }), row('mix@file', 'websecure', { pq: 1, classic: 999, conflicted: 4 }), row('mix@file', 'other', { without: 2 }), row('web@file', 'websecure', { pq: 3 }),
        row('web@docker', 'websecure', { classic: 5 }), row('twin@file', 'websecure', { pq: 1 }), row('websecure-x@file', 'websecure', { classic: 2 }), row('new@file', 'websecure', { other: 3 }), row('dropped@file', 'websecure', { without: 6 })]);

    const mixFew = seen(pool[3], d).includes('few requests');
    check(seen(pool[1], d).includes('pq-seen-pq') && seen(pool[1], d).includes('Seen in traffic: post-quantum') && seen(pool[1], d).includes('7 TLS requests \u00b7 since DF'), 'all post-quantum, with number and period', seen(pool[1], d));
    check(seen(pool[2], d).includes('pq-seen-classic') && seen(pool[2], d).includes('1 TLS request \u00b7 since DF \u00b7 few requests so far') && seen(pool[2], d).includes('no post-quantum') && !mixFew, 'classic', seen(pool[2], d));
    const mix = seen(pool[3], d);
    check(mix.includes('pq-seen-mixed') && mix.includes('Seen in traffic: less than 1% post-quantum') && mix.includes('1000 TLS requests') && mix.includes('2 more requests without') && mix.includes('4 requests in a TLS profile conflict'), 'mixed, with conflict and unlogged ones', mix);
    check(seen(pool[0], d).includes('3 TLS requests') && seen(pool[7], d).includes('5 TLS requests') && seen(pool[7], d).includes('pq-seen-classic'), 'the same name at two providers', [seen(pool[0], d), seen(pool[7], d)]);
    check(seen(pool[4], d).includes('pq-seen-unknown') && seen(pool[4], d).includes('cannot tell them apart'), 'two files with one name get no wrong number', seen(pool[4], d));
    check(seen(pool[8], d).includes('2 TLS requests') && seen(pool[9], d).includes('pq-seen-unknown'), 'a route that is really called websecure-x keeps its own', [seen(pool[8], d), seen(pool[9], d)]);
    c.window._lastRenderedApps = pool.filter(r => r.name !== 'websecure-x');
    check(seen(pool[9], d).includes('2 TLS requests'), 'the name Traefik gives a route with several entry points counts for it', seen(pool[9], d));
    c.window._lastRenderedApps = pool;
    for (const [what, html] of [['no request', seen(route('none'), d)], ['a dropped field', seen(route('dropped'), d)], ['an unknown exchange', seen(route('new'), d)], ['CLF', seen(route('none'), count([], { known: false, reason: 'not_json' }))],
        ['too many routers', seen(route('none'), count([], { rest: { pq: 3 } }))]]) {
        check(html.includes('pq-seen-unknown') && html.includes('since DF') === true && !html.includes('pq-seen-classic') && !html.includes('%') , `${what} is unknown, never classic`, html);
    }
    check(seen(route('none'), count([], { known: false, reason: 'not_json' })).includes('accessLog.format'), 'with the way out', '');
    check(seen(pool[1], { ...d, source: 'lines', lines: 300, whole: false }).includes('last 300 log lines'), 'an old agent names its lines', seen(pool[1], { ...d, source: 'lines', lines: 300, whole: false }));
    for (const [text, app, protocol, live] of [['UDP has no TLS', route('u'), 'udp', null], ['The app behind it decides', route('p'), 'tcp', { tls: { passthrough: true } }], ['not in the access log', route('t'), 'tcp', { tls: {} }], ['No TLS on this route', route('t', { tls: false }), 'tcp', {}],
        ['No TLS on this route', route('h', { tls: false }), 'http', {}], ['Switched off', route('all', { enabled: false }), 'http', null]]) {
        const html = seen(app, d, protocol, live);
        check(html.includes(text) && !html.includes('pq-seen-pq') && !html.includes('Seen in'), `${text}: says it and shows no badge`, html);
    }
    check(!seen(route('"><img src=x onerror=1>'), count([row('"><img src=x onerror=1>@file', '<b>', { pq: 2 })])).includes('<img'), 'hostile names stay out', '');
    check(seen(pool[1], null, 'http', null, false).includes('Counting') && seen(pool[1], null).includes('could not be loaded'), 'before and without a count', '');

    vm.runInContext(grab('routes.js', 'function _conflictedRouter('), c);
    const live = [{ name: 'websecure-conflicted-all@file', entryPoints: ['websecure'] }, { name: 'web-conflicted-old@docker', entryPoints: ['web'] }];
    check(c._conflictedRouter(pool[1], live) === live[0] && c._conflictedRouter(pool[2], live) === null && c._conflictedRouter(pool[1], undefined) === null, 'a route Traefik renamed for a conflict is found', '');

    const shown = [], element = () => ({ style: {}, classList: { add() {}, remove() {} } }), elements = {};
    const page = vm.createContext({
        Promise, String, JSON, document: { getElementById: id => (elements[id] ||= element()), body: { style: {} }, createElement: element }, closeOtherPanels() {}, setDetailDockOpen: () => true, t: x => x, th: x => x, tc: (_c, x) => x,
        agentFetch: async url => ({ json: async () => (url.endsWith('/routers') ? { http: live } : url.endsWith('/services') ? { http: [] } : []) }), findItems: () => [], _routeSeenLoad() {},
        renderDetailPanel: (_app, _protocol, router) => { shown.push(router); return ''; },
    });
    vm.runInContext('let _currentDetailApp = null;' + grab('routes.js', 'function _conflictedRouter(') + grab('routes.js', 'async function openRouteDetail('), page);
    await page.openRouteDetail('all', 'http', pool[1]);
    await page.openRouteDetail('new', 'http', pool[2]);
    check(shown.length === 2 && shown[0] === live[0] && shown[1] === null, 'route details show the router Traefik renamed', shown);

    answer = d;
    c._currentDetailApp = pool[1];
    c._routeSeenLoad(pool[1], 'http', null);
    c._routeSeenLoad(pool[2], 'http', null);
    await new Promise(r => setTimeout(r, 5));
    check(asked === 1 && el.innerHTML.includes('7 TLS requests'), 'one request for every route, and the open one is painted', [asked, el.innerHTML]);
    const ep = (...a) => c._sdEpSeenHtml(...a);
    check(ep('websecure', 'http', 'HTTPS').includes('Seen in traffic: 1% post-quantum') && ep('websecure', 'http', 'HTTPS').includes('since DF') && ep('websecure', 'http', 'HTTPS').includes('4 requests in a TLS profile conflict'), 'an entry point', ep('websecure', 'http', 'HTTPS'));
    check(ep('web', 'http', 'HTTP') === '' && ep('dns', 'udp', 'UDP') === '' && ep('db', 'tcp', 'TCP') === '', 'plain HTTP, UDP and TCP get no badge', [ep('web', 'http', 'HTTP')]);
    vm.runInContext("const _sdList = v => (Array.isArray(v) ? v : []), SD_UDP = { tag: 'UDP', key: 'udp' }, SD_TCP = { tag: 'TCP', key: 'tcp' };" + grab('dashboard.js', 'function _sdEpProto(') + grab('dashboard.js', 'function _sdEpFacts('), c);
    const fact = (address, info, more) => c._sdEpFacts({ name: 'x', address, ...more }, info)[0];
    check(fact(':80', { n: 1, httpN: 1 }) === 'plain HTTP, no TLS' && fact(':53/udp', { udpN: 1 }) === 'UDP, no TLS' && fact(':5432', { tcpN: 1 }) === 'TCP is not in the access log' && fact(':443', { n: 1, httpN: 1 }) === undefined && fact(':81', { n: 0 }) === undefined, 'but say what they are',
        [fact(':80', { n: 1, httpN: 1 }), fact(':53/udp', { udpN: 1 }), fact(':5432', { tcpN: 1 }), fact(':443', { httpN: 1 })]);
    vm.runInContext("let _logFacet = { pq: 'classic' }, _allLogLines = Array(100);" + grab('logs.js', 'function _lgPqLoadedNote(') + grab('logs.js', 'function _lgPqBeyond('), c);
    d.classic = 2000;
    check(c._lgPqBeyond() === 'The number covers the whole log, the list only the last 100 lines. None of them matches.', 'a click that finds nothing in the loaded lines says why', c._lgPqBeyond());
    d.classic = 0;
    check(c._lgPqBeyond() === '', 'and says nothing when the log has none', c._lgPqBeyond());
    check(ep('idle', 'http', 'HTTPS').includes('Seen in traffic: unknown') && ep('idle', 'http', 'HTTPS').includes('no TLS request in this period'), 'an entry point nobody used', ep('idle', 'http', 'HTTPS'));
    check(!/Seen/.test(pq.pqBadge('strict') + pq.pqBadge('classic') + pq.pqBadge('default')) && !mix.includes('tm-pq'), 'the badge of a profile has other words and another look', '');
}

    if (fails) process.exit(1);
    console.log('post-quantum: all checks passed');
};
run();
