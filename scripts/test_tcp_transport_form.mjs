import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'routes.js'), 'utf8');
const core = readFileSync(join(root, 'static', 'js', 'core.js'), 'utf8');

function slice(text, from, to, file) {
    const start = text.indexOf(from);
    const end = text.indexOf(to, start);
    if (start < 0 || end < 0) {
        console.error(`could not find ${from} in ${file}`);
        process.exit(1);
    }
    return text.slice(start, end);
}

const code = [
    slice(src, 'const _TCP_TP_TEXT', 'let _routeTabOpen', 'routes.js'),
    slice(src, 'function setTcpTlsMode(', 'function toggleTcpCertResolver(', 'routes.js'),
    slice(core, 'function _atLeast38(', 'const _TP_PQ_CURVES', 'core.js'),
    slice(core, 'function _gate38(', '\n}\n', 'core.js') + '\n}\n',
].join('\n');

let failed = 0;
function check(ok, label, got) {
    if (ok) return;
    failed++;
    console.error('FAIL ' + label + (got === undefined ? '' : ': ' + JSON.stringify(got)));
}

function makeDom() {
    const els = {};
    const mk = (id, extra) => {
        const fields = [];
        const el = Object.assign({
            id, value: '', checked: false, disabled: false, tagName: 'INPUT', style: { display: '' }, dataset: {},
            options: [], classList: { add() {}, remove() {} },
            appendChild(o) { this.options.push(o); },
            querySelectorAll: () => fields,
            _fields: fields,
        }, extra || {});
        els[id] = el;
        return el;
    };
    ['tcpBackendServerName', 'tcpDialTimeout', 'tcpDialKeepAlive', 'tcpTerminationDelay', 'tcpPeerCertSans',
     'tcpStCipherSuites', 'tcpStCurvePreferences', 'useTls', 'tlsPassthrough', 'tcpCertResolverRow'].forEach(id => mk(id));
    ['tcpProxyProtocol', 'tcpStMinVersion', 'tcpStMaxVersion'].forEach(id => {
        const el = mk(id, { tagName: 'SELECT' });
        el.options = id === 'tcpProxyProtocol' ? [{ value: '' }, { value: '1' }, { value: '2' }]
            : ['', 'VersionTLS10', 'VersionTLS11', 'VersionTLS12', 'VersionTLS13'].map(v => ({ value: v }));
    });
    mk('tcpBackendTls', { value: 'false' });
    mk('tcpBackendTlsOn');
    mk('tcpInsecureSkipVerify');
    mk('tcpBackendTlsFields', { style: { display: 'none' } });
    mk('tcpBackendTlsWrap');
    mk('tcpTransportFilesNote', { style: { display: 'none' } });
    const sans = mk('tcpBackendSans38', { style: { display: 'none' } });
    sans._fields.push(els.tcpPeerCertSans);
    const vers = mk('tcpBackendTlsVersions', { style: { display: 'none' } });
    vers._fields.push(els.tcpStMinVersion, els.tcpStMaxVersion, els.tcpStCipherSuites);
    const curves = mk('tcpBackendCurves', { style: { display: 'none' } });
    curves._fields.push(els.tcpStCurvePreferences);
    return els;
}

const els = makeDom();
const document = {
    getElementById: id => els[id] || null,
    querySelectorAll: () => [],
    createElement: () => ({ value: '', textContent: '', dataset: {} }),
};
const api = new Function('document', `${code}
    return { _fillTcpTransport, _gateTcpTransport, _tcpBackendTlsToggle, setTcpTlsMode };`)(document);

api._fillTcpTransport({
    tcpBackendTls: true, tcpBackendServerName: 'db.internal', tcpInsecureSkipVerify: true,
    tcpPeerCertSans: ['a.example', 'spiffe://x/y'], tcpStMinVersion: 'VersionTLS12', tcpStMaxVersion: 'VersionTLS99',
    tcpStCipherSuites: ['TLS_AES_128_GCM_SHA256'], tcpDialTimeout: '10s', tcpTerminationDelay: '-1', tcpProxyProtocol: '2',
    tcpTransportFiles: true,
});
check(els.tcpBackendTls.value === 'true', 'filled TLS posts true', els.tcpBackendTls.value);
check(els.tcpBackendTlsOn.checked === true, 'TLS checkbox checked');
check(els.tcpBackendTlsFields.style.display === '', 'TLS fields shown');
check(els.tcpBackendServerName.value === 'db.internal', 'server name filled');
check(els.tcpInsecureSkipVerify.checked === true, 'skip verify filled');
check(els.tcpPeerCertSans.value === 'a.example\nspiffe://x/y', 'sans joined by line', els.tcpPeerCertSans.value);
check(els.tcpTerminationDelay.value === '-1' && els.tcpDialTimeout.value === '10s', 'timeouts filled');
check(els.tcpProxyProtocol.value === '2', 'proxy filled');
check(els.tcpStMaxVersion.options.some(o => o.value === 'VersionTLS99'), 'unknown select value kept as an option');
check(els.tcpTransportFilesNote.style.display === '', 'file settings note shown');

api.setTcpTlsMode('passthrough', null);
check(els.tcpBackendTls.value === 'false', 'passthrough posts backend TLS off', els.tcpBackendTls.value);
check(els.tcpBackendTlsWrap.style.display === 'none', 'passthrough hides backend TLS');
api.setTcpTlsMode('tls', null);
check(els.tcpBackendTls.value === 'true' && els.tcpBackendTlsWrap.style.display === '', 'leaving passthrough restores it');

api._tcpBackendTlsToggle(false);
check(els.tcpBackendTls.value === 'false' && els.tcpBackendTlsFields.style.display === 'none', 'turning TLS off hides the fields');

api._fillTcpTransport(null);
check(els.tcpBackendTls.value === 'false' && els.tcpDialTimeout.value === '' && els.tcpProxyProtocol.value === '', 'a new route starts empty');
check(els.tcpTransportFilesNote.style.display === 'none', 'note hidden for a new route');

api._gateTcpTransport([3, 6, 0], {});
check(els.tcpBackendTlsVersions.style.display === 'none' && els.tcpStMinVersion.disabled, 'TLS versions gated below 3.7');
check(els.tcpBackendSans38.style.display === 'none' && els.tcpPeerCertSans.disabled, 'SANs gated below 3.8');
api._gateTcpTransport([3, 6, 0], { tcpPeerCertSans: ['a'] });
check(!els.tcpPeerCertSans.disabled, 'a stored value keeps its field open on an old Traefik');
api._gateTcpTransport([3, 8, 2], {});
check(!els.tcpStMinVersion.disabled && !els.tcpStCurvePreferences.disabled && !els.tcpPeerCertSans.disabled, 'all open on 3.8.2');

if (failed) {
    console.error(failed + ' check(s) failed');
    process.exit(1);
}
console.log('tcp transport form: all checks passed');
