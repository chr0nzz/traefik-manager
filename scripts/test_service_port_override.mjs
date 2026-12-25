import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'routes.js'), 'utf8');
const html = readFileSync(join(root, 'internal', 'pages', 'templates', 'modals', 'route_modal.html'), 'utf8');
const grab = name => 'function ' + name + '(' + src.split('function ' + name + '(')[1].split('\n}\n')[0] + '\n}';
const constLine = name => src.split('\n').find(l => l.startsWith('const ' + name + ' '));

const elements = {};
const makeEl = id => {
    const el = { id, value: '', textContent: '', style: {}, focused: false, selected: false,
                 focus() { this.focused = true; }, select() { this.selected = true; } };
    Object.defineProperty(el, 'innerHTML', { set() { throw new Error('innerHTML written on #' + id); }, get() { return ''; } });
    Object.defineProperty(el, 'outerHTML', { set() { throw new Error('outerHTML written on #' + id); }, get() { return ''; } });
    Object.defineProperty(el, 'insertAdjacentHTML', { value() { throw new Error('insertAdjacentHTML on #' + id); } });
    elements[id] = el;
    return el;
};
['http', 'tcp', 'udp'].forEach(p => {
    const cap = p.charAt(0).toUpperCase() + p.slice(1);
    ['RefLive', 'RefLiveText', 'PortShortcutHint', 'PortShortcutLabel'].forEach(s => makeEl(p + s));
    makeEl('serviceRef' + cap);
});
['targetIp', 'targetPort', 'scheme', 'targetIpTcp', 'targetPortTcp', 'targetIpUdp', 'targetPortUdp'].forEach(makeEl);

const calls = [];
const env = {
    document: { getElementById: id => elements[id] || null },
    window: {},
    t: (msg, params) => msg.replace(/\{(\w+)\}/g, (_, k) => String(params[k])),
    setServiceRefMode: (proto, on) => calls.push(['mode', proto, on]),
    _clearBackendRows: proto => calls.push(['clear', proto]),
    _resetBackendKinds: () => calls.push(['kinds']),
    addBackendRow: (proto, d) => calls.push(['row', proto, d]),
    _svcDetach: { http: false, tcp: false, udp: false },
};
env._svcRefSelect = proto => elements['serviceRef' + proto.charAt(0).toUpperCase() + proto.slice(1)];

const body = [constLine('_SVC_LIVE_HOST_RE'), constLine('_SVC_LIVE_MAX'),
    grab('_svcLivePort'), grab('_liveServerOf'), grab('_liveServersOf'), grab('_liveServerText'),
    grab('_refLiveService'), grab('_renderRefLive'), grab('_useAnotherPort')].join('\n')
    + '\nreturn { _liveServerOf, _liveServersOf, _renderRefLive, _useAnotherPort };';
const keys = Object.keys(env);
const api = new Function(...keys, body)(...keys.map(k => env[k]));

let fails = 0;
const check = (label, got, want) => {
    const g = JSON.stringify(got), w = JSON.stringify(want);
    const ok = g === w;
    console.log(`  ${ok ? 'ok  ' : 'FAIL'} ${label} -> ${g}${ok ? '' : ' (want ' + w + ')'}`);
    if (!ok) fails++;
};

const http = url => api._liveServerOf('http', { url });
const addr = address => api._liveServerOf('tcp', { address });
check('docker http url', http('http://172.18.0.5:1935'), { scheme: 'http', host: '172.18.0.5', port: '1935' });
check('https without port uses 443', http('https://app.internal'), { scheme: 'https', host: 'app.internal', port: '443' });
check('ipv6 host keeps brackets', http('http://[fd00::5]:8080'), { scheme: 'http', host: '[fd00::5]', port: '8080' });
check('container name with underscore', http('http://my_app:8080'), { scheme: 'http', host: 'my_app', port: '8080' });
check('javascript scheme refused', http('javascript:alert(1)'), null);
check('h2c refused', http('h2c://10.0.0.1:80'), null);
check('ftp refused', http('ftp://10.0.0.1:21'), null);
check('credentials refused', http('http://user:pass@10.0.0.1:80'), null);
check('path refused', http('http://10.0.0.1:80/x'), null);
check('query refused', http('http://10.0.0.1:80/?a=1'), null);
check('script in host refused', http('http://"><script>alert(1)</script>:80'), null);
check('quote in host refused', http("http://a'b:80"), null);
check('port out of range refused', http('http://10.0.0.1:99999'), null);
check('very long url refused', http('http://' + 'a'.repeat(400) + ':80'), null);
check('non string url refused', http({ toString: () => 'http://10.0.0.1:80' }), null);
check('missing url refused', api._liveServerOf('http', {}), null);
check('tcp address', addr('172.18.0.5:1935'), { host: '172.18.0.5', port: '1935' });
check('tcp ipv6 address', addr('[fd00::5]:53'), { host: '[fd00::5]', port: '53' });
check('tcp port zero refused', addr('10.0.0.1:0'), null);
check('tcp empty host refused', addr(':80'), null);
check('tcp no port refused', addr('10.0.0.1'), null);
check('tcp hostile host refused', addr('<img src=x onerror=alert(1)>:80'), null);
check('tcp very long refused', addr('a'.repeat(400) + ':80'), null);
check('servers list skips bad entries and caps the count',
    api._liveServersOf('http', { loadBalancer: { servers: [{ url: 'javascript:x' }, { url: 'http://10.0.0.2:81' }] } }),
    [{ scheme: 'http', host: '10.0.0.2', port: '81' }]);
check('servers list caps at 20',
    api._liveServersOf('tcp', { loadBalancer: { servers: Array.from({ length: 50 }, (_, i) => ({ address: '10.0.0.' + i + ':80' })) } }).length, 20);
check('servers list tolerates junk', api._liveServersOf('http', { loadBalancer: { servers: 'nope' } }), []);
check('servers list tolerates missing load balancer', api._liveServersOf('http', { weighted: {} }), []);

const hostile = 'own"cast<script>alert(1)</script>@docker';
env.window._tmServices = { live: {
    http: [{ name: hostile, provider: 'docker', servers: [
        { scheme: 'http', host: '172.18.0.5', port: '1935' }, { scheme: 'http', host: '172.18.0.6', port: '1935' }] },
        { name: 'api@internal', provider: 'internal', servers: [{ scheme: 'http', host: '127.0.0.1', port: '8080' }] },
        { name: 'empty@docker', provider: 'docker', servers: [] }],
    tcp: [{ name: 'pg@docker', provider: 'docker', servers: [{ host: '172.18.0.7', port: '5432' }] }],
    udp: [],
} };

elements.serviceRefHttp.value = hostile;
check('renders the live address', api._renderRefLive('http'), true);
check('text is plain and counts extra servers', elements.httpRefLiveText.textContent, 'Traefik sends traffic to http://172.18.0.5:1935 (+1 more)');
check('box shown', elements.httpRefLive.style.display, '');
elements.serviceRefHttp.value = 'api@internal';
check('internal services get no shortcut', api._renderRefLive('http'), false);
check('box hidden', elements.httpRefLive.style.display, 'none');
elements.serviceRefHttp.value = 'empty@docker';
check('services without servers get no shortcut', api._renderRefLive('http'), false);
elements.serviceRefHttp.value = 'unknown@docker';
check('unknown services get no shortcut', api._renderRefLive('http'), false);

elements.serviceRefHttp.value = hostile;
calls.length = 0;
api._useAnotherPort('http');
check('switches to build backends and fills extra rows', calls,
    [['mode', 'http', false], ['clear', 'http'], ['kinds'], ['row', 'http', { scheme: 'http', host: '172.18.0.6', port: '1935' }]]);
check('first row filled', [elements.scheme.value, elements.targetIp.value, elements.targetPort.value], ['http', '172.18.0.5', '1935']);
check('port focused and selected', [elements.targetPort.focused, elements.targetPort.selected], [true, true]);
check('detach flag set', env._svcDetach.http, true);
check('hint shown', elements.httpPortShortcutHint.style.display, '');
check('label is plain text', elements.httpPortShortcutLabel.textContent,
    'traefik.http.services.own"cast<script>alert(1)</script>.loadbalancer.server.port');

elements.serviceRefTcp.value = 'pg@docker';
calls.length = 0;
api._useAnotherPort('tcp');
check('tcp fills its own fields', [elements.targetIpTcp.value, elements.targetPortTcp.value], ['172.18.0.7', '5432']);
check('tcp skips backend kinds', calls, [['mode', 'tcp', false], ['clear', 'tcp']]);
check('tcp label', elements.tcpPortShortcutLabel.textContent, 'traefik.tcp.services.pg.loadbalancer.server.port');

elements.serviceRefUdp.value = 'nothing@docker';
calls.length = 0;
api._useAnotherPort('udp');
check('no live service does nothing', calls, []);
check('udp detach untouched', env._svcDetach.udp, false);

['http', 'tcp', 'udp'].forEach(p => {
    check(p + ' template has the live box, button and hint',
        [`id="${p}RefLive"`, `id="${p}RefLiveText"`, `_useAnotherPort('${p}')`, `id="${p}PortShortcutHint"`, `"id" "${p}PortShortcutLabel"`]
            .every(s => html.includes(s)), true);
});
check('save sends detachServiceRef only on edit', /_svcDetach\[currentProto\] && document\.getElementById\('isEdit'\)\.value === 'true'\)\s*\{\s*fd\.append\('detachServiceRef', 'true'\)/.test(src), true);
check('switching mode clears the detach flag', /_svcDetach\[proto\] = false;/.test(grab('setServiceRefMode')), true);

console.log(fails ? `\n${fails} check(s) failed` : '\nall checks passed');
process.exit(fails ? 1 : 0);
