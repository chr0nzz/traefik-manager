import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const read = f => readFileSync(join(root, 'static', 'js', f), 'utf8');

function grab(src, head) {
    const start = src.indexOf(head);
    if (start < 0) { console.error('could not find ' + head); process.exit(1); }
    return src.slice(start, src.indexOf('\n}\n', start) + 3);
}

let failures = 0;
function check(label, got, want) {
    if (JSON.stringify(got) !== JSON.stringify(want)) {
        failures++;
        console.error(`FAIL ${label}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
    }
}

const core = read('core.js'), mw = read('middlewares.js'), routes = read('routes.js');
let version = '3.8.0';
let els = {};
const field = (value = '') => ({ value, checked: false, disabled: false });
const box = fields => ({ style: {}, querySelectorAll: () => fields });
const env = `let _activeAgent = null;
const document = { getElementById: id => els()[id] || null };
const agentFetch = async () => { const v = version(); if (v === 'down') throw new Error('x'); return { ok: true, json: async () => ({ Version: v }) }; };
const t = s => s;
`;
const make = (body, out) => new Function('els', 'version', env + body + '\nreturn ' + out)(() => els, () => version);

const gate = grab(core, 'async function _traefikVersionParts(') + grab(core, 'function _atLeast38(') 
    + core.slice(core.indexOf('function _atLeast37('), core.indexOf('function _gate38(')) + grab(core, 'function _gate38(');
const { _traefikVersionParts, _atLeast38 } = make(gate, '{ _traefikVersionParts, _atLeast38 }');
for (const [v, want] of [['3.8.0', true], ['v3.8.0-rc.1', true], ['3.10.2', true], ['4.0.0', true],
    ['3.7.20', false], ['2.11.64', false], ['', false], ['down', false]]) {
    version = v;
    check('gate for ' + v, _atLeast38(await _traefikVersionParts()), want);
}

const start = routes.indexOf('const _ROUTE_38 = {');
const apply = make(gate + routes.slice(start, routes.indexOf('\n}\n', routes.indexOf('async function _applyRoute38(')) + 3), '_applyRoute38');
function routeForm() {
    const f = Object.fromEntries(['routerReadTimeout', 'routerWriteTimeout', 'backendReadTimeout', 'backendWriteTimeout', 'peerCertSans']
        .map(id => [id, field('stale')]));
    els = { ...f, httpRouterTimeouts38: box([f.routerReadTimeout, f.routerWriteTimeout]),
        httpBackend38: box([f.backendReadTimeout, f.backendWriteTimeout, f.peerCertSans]) };
}
const state = () => [els.httpRouterTimeouts38.style.display === '', els.httpBackend38.style.display === '',
    !els.routerReadTimeout.disabled, !els.peerCertSans.disabled];

version = '3.8.0'; routeForm(); await apply(null);
check('new route on 3.8 shows everything', state(), [true, true, true, true]);
check('new route starts empty', [els.routerReadTimeout.value, els.peerCertSans.value], ['', '']);
version = '3.7.20'; routeForm(); await apply(null);
check('an older Traefik is never offered or sent the fields', state(), [false, false, false, false]);
version = 'down'; routeForm(); await apply(null);
check('an unknown version is treated as older', state(), [false, false, false, false]);
version = '3.7.20'; routeForm(); await apply({ peerCertSans: ['a.b', 'c.d'] });
check('values already in the file stay editable', state(), [false, true, false, true]);
check('names are one per line', els.peerCertSans.value, 'a.b\nc.d');
version = '3.8.0'; routeForm(); const first = apply({ routerReadTimeout: '5s' }); const second = apply({ routerReadTimeout: '9s' });
await Promise.all([first, second]);
check('the last route opened wins', els.routerReadTimeout.value, '9s');

const rows = new Function('const t = (s, v) => s.replace(/\\{(\\w+)\\}/g, (_, k) => v[k]);\n'
    + grab(routes, 'function _routerTimeoutRows(') + '\nreturn _routerTimeoutRows')();
check('no router timeouts, no row', rows({}, null), []);
check('router timeouts from the file', rows({ routerReadTimeout: '30s', routerWriteTimeout: '0s' }, null),
    [['Router timeouts', 'read 30s, write 0s', false]]);
check('router timeouts from Traefik for other providers', rows({}, { respondingTimeouts: { readTimeout: '15s' } }),
    [['Router timeouts', 'read 15s, write -', false]]);
check('the file value wins', rows({ routerReadTimeout: '5s' }, { respondingTimeouts: { readTimeout: '15s' } }),
    [['Router timeouts', 'read 5s, write -', false]]);

const builder = make('const _wizardTemplates = new Set(["buffering","tap"]); const _wizKeyMap = {}; let _mwMonacoEditor = null;'
    + grab(mw, 'function buildYamlFromWizard(') + grab(mw, 'function _wizardProblem('), '{ buildYamlFromWizard, _wizardProblem }');
function wizard(tpl, values, checks) {
    els = { mwTemplate: { value: tpl }, middlewareContent: { value: '' } };
    for (const [k, v] of Object.entries(values)) els[k] = { ...field(v) };
    for (const k of checks) els[k] = { ...field(), checked: true };
    builder.buildYamlFromWizard();
    return els.middlewareContent.value;
}
check('buffering without the new options is unchanged', wizard('buffering', { wizBufReq: '1', wizBufRes: '2' }, []),
    'buffering:\n  maxRequestBodyBytes: 1\n  maxResponseBodyBytes: 2');
check('buffering off in both directions', wizard('buffering', { wizBufReq: '1', wizBufRes: '2' }, ['wizBufNoReq', 'wizBufNoRes']),
    'buffering:\n  maxRequestBodyBytes: 1\n  maxResponseBodyBytes: 2\n  disableRequestBuffer: true\n  disableResponseBuffer: true');
wizard('buffering', { wizBufRetry: 'Attempts() < 2' }, ['wizBufNoRes']);
check('a retry expression needs buffering', builder._wizardProblem('buffering') !== '', true);
wizard('buffering', { wizBufRetry: 'Attempts() < 2' }, []);
check('a retry expression with buffering is fine', builder._wizardProblem('buffering'), '');
check('tap with both directions', wizard('tap', { wizTapReqService: 'audit', wizTapReqPath: '/r', wizTapReqBodySize: '4096',
    wizTapResService: 'audit2', wizTapResTimeout: '5s', wizTapResHeaders: 'X-Request-Id\nX-B' }, ['wizTapReqOn', 'wizTapReqReject', 'wizTapResOn']),
    'tap:\n  request:\n    service: "audit"\n    path: "/r"\n    recordBody: true\n    maxRecordBodySize: 4096\n    rejectOnRecordError: true'
    + '\n  response:\n    service: "audit2"\n    timeout: "5s"\n    requestHeaders:\n      - "X-Request-Id"\n      - "X-B"');
check('tap is complete', builder._wizardProblem('tap'), '');
wizard('tap', {}, []);
check('tap needs a direction', builder._wizardProblem('tap') !== '', true);
wizard('tap', { wizTapReqService: '' }, ['wizTapReqOn']);
check('tap needs a service', builder._wizardProblem('tap') !== '', true);

if (failures) process.exit(1);
console.log('ok');
