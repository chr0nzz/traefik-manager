import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const read = f => readFileSync(join(root, 'static', 'js', f), 'utf8');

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

let failures = 0;
function check(label, got, want) {
    if (JSON.stringify(got) !== JSON.stringify(want)) {
        failures++;
        console.error(`FAIL ${label}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
    }
}

class El {
    constructor(tag, id, opts) {
        this.tagName = tag;
        this.id = id;
        this.style = {};
        this.dataset = {};
        this.disabled = false;
        this.children = [];
        this.listeners = {};
        this.innerHTMLWrites = 0;
        this._value = '';
        this.options = [];
        if (tag === 'SELECT') for (const v of opts || []) this.appendChild(Object.assign(new El('OPTION'), { value: v, textContent: v }));
    }
    get value() { return this._value; }
    set value(v) {
        if (this.tagName === 'SELECT') this._value = this.options.some(o => o.value === v) ? v : '';
        else this._value = String(v);
    }
    set innerHTML(_v) { this.innerHTMLWrites++; }
    appendChild(child) {
        this.children.push(child);
        if (this.tagName === 'SELECT') {
            this.options.push(child);
            child.remove = () => { this.options = this.options.filter(o => o !== child); };
        }
        return child;
    }
    addEventListener(type, fn) { (this.listeners[type] = this.listeners[type] || []).push(fn); }
    fire(type) { (this.listeners[type] || []).forEach(fn => fn()); }
    querySelectorAll() { return this.children; }
    classList = { on: false, toggle: (c, on) => { this.classList.on = on === undefined ? !this.classList.on : !!on; }, contains: () => this.classList.on };
}

const VERSIONS = ['', 'VersionTLS10', 'VersionTLS11', 'VersionTLS12', 'VersionTLS13'];
let els = {};
let version = '3.8.2';
const box = (id, kids) => { const b = new El('DIV', id); kids.forEach(k => b.appendChild(k)); return b; };
const env = `let _activeAgent = null;
const document = { getElementById: id => els()[id] || null, createElement: tag => new El(tag.toUpperCase()) };
const agentFetch = async () => { const v = version(); if (v === 'down') throw new Error('x'); return { ok: true, json: async () => ({ Version: v }) }; };
const t = (s, v) => String(s).replace(/\\{(\\w+)\\}/g, (_, k) => (v || {})[k]);
const th = s => s, thc = (_c, s) => s;
`;
const make = (body, out) => new Function('els', 'version', 'El', env + body + '\nreturn ' + out)(() => els, () => version, El);

const core = read('core.js'), routes = read('routes.js'), stat = read('static-config.js');
const gate = grab(core, 'async function _traefikVersionParts(') + grab(core, 'function _atLeast38(')
    + grab(core, 'function _atLeast37(', 'function _gate38(') + grab(core, 'function _gate38(')
    + grab(core, 'function _esc(') + grab(core, 'function _dList(');

const { _traefikVersionParts, _atLeast37, _hasTransportTls, _tpTlsStrict, _dList, _esc } =
    make(gate, '{ _traefikVersionParts, _atLeast37, _hasTransportTls, _tpTlsStrict, _dList, _esc }');
for (const [v, want37, wantTp] of [['3.8.2', true, true], ['v3.8.2-rc.1', true, true], ['3.8.10', true, true], ['3.9.0', true, true],
    ['4.0.0', true, true], ['3.8.1', true, false], ['3.8.0', true, false], ['3.7.22', true, true], ['3.7.30', true, true],
    ['3.7.21', true, false], ['3.7.0', true, false], ['3.6.9', false, false],
    ['2.11.30', false, false], ['', false, false], ['down', false, false]]) {
    version = v;
    const parts = await _traefikVersionParts();
    check('3.7 gate for ' + v, _atLeast37(parts), want37);
    check('transport TLS gate for ' + v, _hasTransportTls(parts), wantTp);
}
check('TLS 1.3 minimum is strict', _tpTlsStrict('VersionTLS13', ''), true);
check('post-quantum only curves are strict', _tpTlsStrict('', 'X25519MLKEM768\nMLKEM1024'), true);
check('a classical curve is not strict', _tpTlsStrict('VersionTLS12', 'X25519MLKEM768\nX25519'), false);
check('nothing set is not strict', _tpTlsStrict('', ''), false);

const routeSrc = routes.slice(routes.indexOf('const _ROUTE_38 = {'),
    routes.indexOf('\n}\n', routes.indexOf('async function _applyRoute38(')) + 3);
const route = make(gate + 'let currentProto = "http";\n' + routeSrc,
    '{ apply: _applyRoute38, problem: _routeTpTlsProblem }');

function routeForm() {
    const f = {};
    for (const id of ['routerReadTimeout', 'routerWriteTimeout', 'backendReadTimeout', 'backendWriteTimeout', 'peerCertSans',
        'stCipherSuites', 'stCurvePreferences']) f[id] = new El('TEXTAREA', id);
    f.stMinVersion = new El('SELECT', 'stMinVersion', VERSIONS);
    f.stMaxVersion = new El('SELECT', 'stMaxVersion', VERSIONS);
    const curves = box('httpBackendCurves', [f.stCurvePreferences]);
    els = { ...f, stTlsWarn: new El('P', 'stTlsWarn'),
        httpRouterTimeouts38: box('httpRouterTimeouts38', [f.routerReadTimeout, f.routerWriteTimeout]),
        httpBackend38: box('httpBackend38', [f.backendReadTimeout, f.backendWriteTimeout, f.peerCertSans]),
        httpBackendCurves: curves,
        httpBackendTls: box('httpBackendTls', [f.stMinVersion, f.stMaxVersion, f.stCipherSuites, f.stCurvePreferences]) };
}
const shown = id => els[id].style.display === '';
const rstate = () => [shown('httpBackendTls'), !els.stMinVersion.disabled, !els.stCipherSuites.disabled,
    shown('httpBackendCurves'), !els.stCurvePreferences.disabled];

version = '3.8.2'; routeForm(); await route.apply(null);
check('3.8.2 shows every field', rstate(), [true, true, true, true, true]);
check('a new route starts empty', [els.stMinVersion.value, els.stCipherSuites.value, els.stCurvePreferences.value], ['', '', '']);
version = '3.8.1'; routeForm(); await route.apply(null);
check('3.8.1 shows versions and ciphers, not curves', rstate(), [true, true, true, false, false]);
version = '3.7.22'; routeForm(); await route.apply(null);
check('3.7.22 shows every field', rstate(), [true, true, true, true, true]);
version = '3.7.21'; routeForm(); await route.apply(null);
check('3.7.21 shows versions and ciphers, not curves', rstate(), [true, true, true, false, false]);
version = '3.6.9'; routeForm(); await route.apply(null);
check('3.6 hides and disables everything', rstate(), [false, false, false, false, false]);
version = 'down'; routeForm(); await route.apply(null);
check('an unknown version is treated as older', rstate(), [false, false, false, false, false]);
version = '3.8.1'; routeForm();
await route.apply({ stMinVersion: 'VersionTLS12', stMaxVersion: 'VersionTLS13', stCurvePreferences: ['X25519MLKEM768'] });
check('older Traefik: curves stay hidden and are not sent even with a value', rstate(), [true, true, true, false, false]);

const app = { stMinVersion: 'VersionTLS12', stMaxVersion: 'VersionTLS13',
    stCipherSuites: ['TLS_AES_128_GCM_SHA256', 'TLS_AES_256_GCM_SHA384'], stCurvePreferences: ['X25519MLKEM768', 'X25519'] };
version = '3.8.2'; routeForm(); await route.apply(app);
check('edit loads the values', [els.stMinVersion.value, els.stMaxVersion.value, els.stCipherSuites.value, els.stCurvePreferences.value],
    ['VersionTLS12', 'VersionTLS13', 'TLS_AES_128_GCM_SHA256\nTLS_AES_256_GCM_SHA384', 'X25519MLKEM768\nX25519']);
check('no warning for classical settings', els.stTlsWarn.style.display, 'none');
els.stMinVersion.value = 'VersionTLS13'; els.stMinVersion.fire('change');
check('TLS 1.3 minimum shows the warning', els.stTlsWarn.style.display, '');
els.stMinVersion.value = ''; els.stMinVersion.fire('change');
els.stCurvePreferences.value = 'MLKEM1024'; els.stCurvePreferences.fire('input');
check('post-quantum only curves show the warning', els.stTlsWarn.style.display, '');
els.stCurvePreferences.value = 'MLKEM1024\nX25519'; els.stCurvePreferences.fire('input');
check('a classical curve hides the warning', els.stTlsWarn.style.display, 'none');

const hostile = '<img src=x onerror=alert(1)>';
version = '3.8.2'; routeForm(); await route.apply({ stMinVersion: hostile, stCipherSuites: [hostile] });
const extra = els.stMinVersion.options.find(o => o.dataset.tpExtra);
check('an unknown version from the file is kept as a text option', [els.stMinVersion.value, extra && extra.textContent], [hostile, hostile]);
check('nothing is written as HTML', els.stMinVersion.innerHTMLWrites, 0);
check('a hostile cipher stays text in the textarea', els.stCipherSuites.value, hostile);
await route.apply({ stMinVersion: 'VersionTLS12' });
check('the extra option goes away on the next route', els.stMinVersion.options.some(o => o.dataset.tpExtra), false);

version = '3.8.1'; routeForm(); await route.apply({ stMinVersion: 'VersionTLS12' });
check('3.8.1 a minimum needs a maximum', route.problem() !== '', true);
els.stMaxVersion.value = 'VersionTLS13';
check('3.8.1 a minimum with a maximum is fine', route.problem(), '');
version = '3.8.2'; routeForm(); await route.apply({ stMinVersion: 'VersionTLS12' });
check('3.8.2 takes a minimum alone', route.problem(), '');
version = '3.7.22'; routeForm(); await route.apply({ stMinVersion: 'VersionTLS12' });
check('3.7.22 takes a minimum alone', route.problem(), '');
version = '3.7.21'; routeForm(); await route.apply({ stMinVersion: 'VersionTLS12' });
check('3.7.21 needs a maximum', route.problem() !== '', true);
version = '3.8.2'; routeForm(); const first = route.apply({ stMinVersion: 'VersionTLS10' }); const second = route.apply({ stMinVersion: 'VersionTLS13' });
await Promise.all([first, second]);
check('the last route opened wins', els.stMinVersion.value, 'VersionTLS13');

check('detail list escapes hostile names', _dList([hostile], 'd-on').includes('<img'), false);
check('detail version row escapes', _esc(hostile).includes('<'), false);

const staticSrc = grab(stat, 'function _sfTpTlsFields(', 'function _renderStaticSystem(')
    + grab(stat, 'function staticToggle(') + grab(stat, 'function _staticToggleState(') + grab(stat, 'function _setStaticToggle(');
const sf = make(gate + staticSrc, '{ html: _sfTpTlsFields, sync: _sfSyncTpTls, payload: _sfTpTlsPayload }');

const html = sf.html('sfSt', 'tip');
for (const id of ['sfStMinVersion', 'sfStMaxVersion', 'sfStCiphers', 'sfStCurves']) {
    const tag = html.match(new RegExp(`<(?:select|textarea)[^>]*id="${id}"[^>]*>`));
    check(id + ' starts disabled', !!tag && /\sdisabled/.test(tag[0]), true);
}
check('the static block starts hidden', /id="sfStTlsBox"[^>]*display:none/.test(html), true);

function staticForm() {
    els = { sfTcpStBox: new El('DIV', 'sfTcpStBox'), sfStrictBox: new El('DIV', 'sfStrictBox'),
        'staticT-strictHttpSt': new El('DIV', 'staticT-strictHttpSt') };
    for (const p of ['sfSt', 'sfTcpSt']) {
        const f = { MinVersion: new El('SELECT', p + 'MinVersion', VERSIONS), MaxVersion: new El('SELECT', p + 'MaxVersion', VERSIONS),
            Ciphers: new El('TEXTAREA', p + 'Ciphers'), Curves: new El('TEXTAREA', p + 'Curves') };
        for (const [k, v] of Object.entries(f)) els[p + k] = v;
        els[p + 'TlsWarn'] = new El('P', p + 'TlsWarn');
        els[p + 'TlsBox'] = box(p + 'TlsBox', Object.values(f));
    }
}
const st = { minVersion: 'VersionTLS12', maxVersion: 'VersionTLS13', cipherSuites: ['TLS_AES_128_GCM_SHA256'], curvePreferences: ['X25519MLKEM768'] };
const tcp = { tls: { minVersion: 'VersionTLS13', curvePreferences: ['MLKEM1024'] } };

version = '3.8.2'; staticForm(); await sf.sync(st, tcp, { strictHTTPServersTransport: true });
check('static 3.8.2 shows both blocks and the toggle', [shown('sfStTlsBox'), shown('sfTcpStTlsBox'), shown('sfTcpStBox'), shown('sfStrictBox')],
    [true, true, true, true]);
check('static values load', [els.sfStMinVersion.value, els.sfStCiphers.value, els.sfTcpStMinVersion.value, els.sfTcpStCurves.value],
    ['VersionTLS12', 'TLS_AES_128_GCM_SHA256', 'VersionTLS13', 'MLKEM1024']);
check('the strict toggle loads', els['staticT-strictHttpSt'].classList.on, true);
check('both warnings show for post-quantum only curves', [els.sfStTlsWarn.style.display, els.sfTcpStTlsWarn.style.display], ['', '']);
check('static payload sends every field', sf.payload(), {
    st_min_version: 'VersionTLS12', st_max_version: 'VersionTLS13', st_cipher_suites: ['TLS_AES_128_GCM_SHA256'], st_curve_preferences: ['X25519MLKEM768'],
    tcp_st_min_version: 'VersionTLS13', tcp_st_max_version: '', tcp_st_cipher_suites: [], tcp_st_curve_preferences: ['MLKEM1024'],
    strict_http_st: true });

version = '3.8.1'; staticForm(); await sf.sync(st, tcp, { strictHTTPServersTransport: true });
check('static 3.8.1 hides everything', [shown('sfStTlsBox'), shown('sfTcpStTlsBox'), shown('sfTcpStBox'), shown('sfStrictBox')],
    [false, false, false, false]);
check('static 3.8.1 sends nothing, so the file keeps its values', sf.payload(), {});
for (const [v, open] of [['3.7.21', false], ['3.7.22', true], ['3.8.0', false]]) {
    version = v; staticForm(); await sf.sync(st, tcp, { strictHTTPServersTransport: true });
    check('static ' + v + ' blocks and toggle', [shown('sfStTlsBox'), shown('sfTcpStTlsBox'), shown('sfTcpStBox'), shown('sfStrictBox')],
        [open, open, open, open]);
}

version = '3.8.2'; staticForm(); await sf.sync({ minVersion: hostile, cipherSuites: [hostile] }, null, null);
check('a hostile static version is a text option', els.sfStMinVersion.options.find(o => o.dataset.tpExtra)?.textContent, hostile);
check('no static HTML writes', els.sfStMinVersion.innerHTMLWrites, 0);
check('a missing TCP block loads empty', [els.sfTcpStMinVersion.value, els.sfTcpStCurves.value], ['', '']);

if (failures) process.exit(1);
console.log('ok');
