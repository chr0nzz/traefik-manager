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
const bar = {
    dataset: { pqMin: 'min', pqMax: 'max', pqCurves: 'curves', pqWho: 'clients' },
    innerHTML: '',
    querySelector: () => ({ innerHTML: '' }),
    querySelectorAll: () => [],
};
const ctx = {
    document: { getElementById: id => fields[id] || null, querySelectorAll: () => [bar] },
    Event: class { constructor(type) { this.type = type; } },
    t: s => s, th: s => s, tc: (_c, s) => s, thc: (_c, s) => s,
    _esc: s => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;'),
    _confirm: async () => { asked++; return answer; },
};
vm.createContext(ctx);
const head = ["const _TP_PQ_CURVES", "const PQ_HYBRIDS", "function pqSupported(", "function tlsCurveIsPq(", "function pqShare(",
    "function pqClass(", "function pqBadge(", "function _pqField(", "function pqRefresh(", "function _pqTouch(", "function _pqSetSelect(", "async function pqPreset("];
for (const h of head) vm.runInContext(grab('core.js', h, h.startsWith('const') ? ';\n' : '\n}\n'), ctx);
vm.runInContext('this.api = { PQ_HYBRIDS, pqSupported, tlsCurveIsPq, pqShare, pqClass, pqBadge, pqPreset };', ctx);
const pq = ctx.api;

check(pq.pqClass('', []) === 'default', 'no curves is the Traefik default', pq.pqClass('', []));
check(pq.pqClass('', 'X25519\nCurveP256') === 'classic', 'classic curves only', '');
check(pq.pqClass('', ['X25519MLKEM768', 'X25519']) === 'preferred', 'mixed is preferred', '');
check(pq.pqClass('VersionTLS13', ['X25519MLKEM768', 'SecP256r1MLKEM768']) === 'strict', 'hybrids only is strict', '');
check(pq.pqClass('', 'x25519mlkem768') === 'strict', 'lower case names count', '');

check(pq.pqSupported([3, 8, 1]) && pq.pqSupported([3, 9, 0]) && pq.pqSupported([4, 0, 0]), 'Traefik 3.8.1 and later', '');
check(!pq.pqSupported([3, 8, 0]) && !pq.pqSupported([3, 7, 30]) && !pq.pqSupported(null), 'older Traefik', '');

const share = pq.pqShare([{ tlsCurve: 'X25519MLKEM768' }, { tlsCurve: 'X25519' }, { tlsCurve: '' }, {}, { tlsCurve: 'SecP384r1MLKEM1024' }]);
check(share.tls === 3 && share.pq === 2 && share.classic === 1 && share.pct === 67, 'share counts only TLS requests', share);
check(pq.pqShare([]).pct === null, 'no TLS requests gives no percentage', pq.pqShare([]));

const badge = pq.pqBadge('classic');
check(badge.includes('tm-pq-classic') && !badge.includes('<script'), 'badge markup', badge);
check(pq.pqBadge('"><img src=x onerror=alert(1)>') === '', 'an unknown class renders nothing', pq.pqBadge('"><img>'));

const run = async () => {
    field('min', 'VersionTLS12', 'SELECT', ['', 'VersionTLS12', 'VersionTLS13']);
    field('max', 'VersionTLS12', 'SELECT', ['', 'VersionTLS12', 'VersionTLS13']);
    field('curves', 'X25519');
    const btn = { closest: () => bar };

    answer = false;
    await pq.pqPreset(btn, 'strict');
    check(asked === 1 && fields.curves.value === 'X25519' && fields.min.value === 'VersionTLS12', 'a declined strict preset changes nothing', fields);

    answer = true;
    await pq.pqPreset(btn, 'strict');
    check(fields.min.value === 'VersionTLS13', 'strict sets TLS 1.3', fields.min.value);
    check(fields.max.value === '', 'strict clears a maximum below TLS 1.3', fields.max.value);
    check(fields.curves.value === pq.PQ_HYBRIDS.join('\n'), 'strict lists the hybrids', fields.curves.value);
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
    check(dctx.lines() === 5000, 'the card starts at the largest step', dctx.lines());
    store.pqLines = 200;
    check(dctx.lines() === 200, 'a saved step is used', dctx.lines());
    store.pqLines = 999999;
    check(dctx.lines() === 5000, 'a saved value that is not a step falls back to the largest', dctx.lines());
    store.pqLines = '1e3';
    check(dctx.lines() === 5000, 'a tampered value falls back', dctx.lines());

{
    const grid = { card: '', querySelector: () => (grid.card ? { remove() { grid.card = ''; } } : null), insertAdjacentHTML(_at, html) { grid.card = html; } };
    const store = {}, prefs = {};
    let reply = null;
    const tls = { tlsCurve: 'X25519MLKEM768' };
    const reads = (lines, more = {}) => { reply = async () => ({ ok: true, json: async () => ({ lines, ...more }) }); };
    const c = vm.createContext({
        document: { getElementById: () => grid }, Date, Promise,
        t: s => s, th: s => s, tc: (_c, s) => s, thc: (_c, s) => s, tn: s => s, tmHtml: s => s, tmDigits: String, _esc: String, _sdNum: String, _sdFlag: () => '', SD_SEP: ' ',
        tmPref: k => prefs[k], tmSetPref: (k, v) => { prefs[k] = v; }, LG_LINE_STEPS: [100, 1000],
        tabCacheGet: k => store[k] || null, tabCachePut: (k, v) => { store[k] = JSON.parse(JSON.stringify(v)); },
        agentFetch: () => reply(), parseLogLine: l => (l === 'tls' ? tls : {}), pqShare: pq.pqShare,
    });
    const src = readFileSync(join(root, 'static', 'js', 'dashboard.js'), 'utf8');
    vm.runInContext(src.slice(src.indexOf('const SD_PQ_TTL'), src.indexOf('function _sdGo(')), c);
    const again = async (next) => { next(); await vm.runInContext('_sdPq.at = 1; _sdPqLoad()', c); return grid.card; };

    check(await again(() => reads(['http'])) === '', 'no card on an install that never had a TLS request', grid.card);
    check((await again(() => reads(['tls', 'http']))).includes('100%'), 'a TLS request brings the card', grid.card);
    check((await again(() => reads(['http']))).includes('No TLS request in this window.'), 'the card stays without TLS requests in the lines', grid.card);
    check(grid.card.includes('pqlines=100') && grid.card.includes('>-<'), 'with the choice of lines and no percentage', grid.card);
    await again(() => reads(['tls']));
    for (const [what, fail] of [['an error', () => { reply = async () => ({ ok: false, json: async () => ({ error: 'busy' }) }); }],
        ['an answer that is no JSON', () => { reply = async () => ({ ok: true, json: async () => { throw new Error('x'); } }); }],
        ['a lost connection', () => { reply = async () => { throw new Error('x'); }; }]]) {
        check((await again(fail)).includes('100%'), `the card stays after ${what}`, grid.card);
        await vm.runInContext('_sdPqPaint()', c);
        check(grid.card.includes('100%'), `and when it is drawn again after ${what}`, grid.card);
    }
    await again(() => reads(['http']));
    vm.runInContext("_sdPq = { key: null, at: 0, share: null, lines: 0, busy: false }; _sdPqPaint()", c);
    check(grid.card.includes('No TLS request in this window.'), 'the card is there after a reload', grid.card);
}

    if (fails) process.exit(1);
    console.log('post-quantum: all checks passed');
};
run();
