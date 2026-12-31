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
const server = (version, accepted, more = {}) => ({ ok: true, version, known: true, accepted, strict: accepted.filter(c => c !== 'MLKEM1024'), classic: CLASSIC,
    default: true, warns: false, logsCurve: false, newer: false, ...more });
let curvesAnswer = null, curvesAsked = '';
const ctx = {
    document: { getElementById: id => fields[id] || null, querySelectorAll: () => [bar] },
    Event: class { constructor(type) { this.type = type; } },
    t: (s, v) => s.replace(/\{(\w+)\}/g, (_m, k) => (v || {})[k]), th: s => s, tmList: l => l.join(', '), pqRefreshAll: () => pq.pqRefresh(bar), _activeAgent: null, encodeURIComponent,
    fetch: async url => { curvesAsked = url; if (!curvesAnswer) throw new Error('x'); return { ok: true, json: async () => curvesAnswer }; }, tc: (_c, s) => s, thc: (_c, s) => s,
    _esc: s => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;'),
    _confirm: async () => { asked++; return answer; },
};
vm.createContext(ctx);
const head = ["let _pqSupport", "function _pqServer(", "function pqSupport(", "async function pqLoad(", "function _pqNames(", "function pqNotAccepted(", "function tlsCurveIsPq(",
    "function pqShare(", "function pqClass(", "function _pqDefaultText(", "function pqBadge(", "function _pqNote(", "function _pqField(", "function pqRefresh(", "function _pqTouch(", "function _pqSetSelect(", "async function pqPreset("];
for (const h of head) vm.runInContext(grab('core.js', h, h.startsWith('let') ? ';\n' : '\n}\n'), ctx);
vm.runInContext('this.api = { tlsCurveIsPq, pqShare, pqClass, pqBadge, pqPreset, pqRefresh, pqLoad, pqNotAccepted };', ctx);
const pq = ctx.api;

check(pq.pqClass('', []) === 'default', 'no curves is the Traefik default', pq.pqClass('', []));
check(pq.pqClass('', 'X25519\nCurveP256') === 'classic', 'classic curves only', '');
check(pq.pqClass('', ['X25519MLKEM768', 'X25519']) === 'preferred', 'mixed is preferred', '');
check(pq.pqClass('VersionTLS13', ['X25519MLKEM768', 'SecP256r1MLKEM768']) === 'strict', 'hybrids only is strict', '');
check(pq.pqClass('', 'x25519mlkem768') === 'strict', 'lower case names count', '');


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
    check(fields.curves.value === HYBRIDS.join('\n'), 'strict lists the hybrids', fields.curves.value);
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
