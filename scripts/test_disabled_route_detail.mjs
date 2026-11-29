import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'routes.js'), 'utf8');

function slice(from, to) {
    const start = src.indexOf(from);
    const end = src.indexOf(to, start);
    if (start < 0 || end < 0) {
        console.error(`could not find ${from} in static/js/routes.js`);
        process.exit(1);
    }
    return src.slice(start, end);
}

let failed = 0;
function check(label, got, want) {
    if (JSON.stringify(got) === JSON.stringify(want)) return;
    failed++;
    console.error(`FAIL ${label}: ${JSON.stringify(got)}`);
}

const tls = new Function('app', 'liveRouter', `
    ${slice('const hasTls =', 'const tlsInfo')}
    ${slice('const savedTls =', 'let tlsSection')}
    return tlsData && { resolver: tlsData.certResolver || '', options: tlsData.options || '', passthrough: !!tlsData.passthrough };
`);

check('http resolver', tls({ tls: true, entryPoints: ['websecure'], certResolver: 'letsencrypt', tlsOptionsProfile: 'modern' }, null),
    { resolver: 'letsencrypt', options: 'modern', passthrough: false });
check('http external cert', tls({ tls: true, entryPoints: ['websecure'], certResolver: '' }, null),
    { resolver: '', options: '', passthrough: false });
check('http without tls', tls({ tls: false, entryPoints: ['https'] }, null), null);
check('tcp passthrough', tls({ tls: { passthrough: true }, certResolver: '' }, null),
    { resolver: '', options: '', passthrough: true });
check('tcp empty tls', tls({ tls: {}, certResolver: '' }, null), { resolver: '', options: '', passthrough: false });
check('live router wins', tls({ tls: false }, { tls: { certResolver: 'live' } }),
    { resolver: 'live', options: '', passthrough: false });

const detect = new Function('app', 'list', 'pool', `
    const window = { _lastRenderedApps: pool };
    ${slice('function _detectServiceRef(', 'function setProtocol(')}
    return _detectServiceRef(app, 'http', list).refMode;
`);
const row = { name: 'web', service_name: 'pool', protocol: 'http', servers: ['http://10.0.0.1:80'] };
check('saved service is editable', detect({ ...row, enabled: false }, [], [row]), false);
check('provider service is a reference', detect({ ...row, enabled: false, servers: [] }, [], [row]), true);
check('enabled route is unchanged', detect({ ...row, enabled: true }, [], [row]), true);
check('shared service is a reference', detect({ ...row, enabled: false }, ['pool'], [row, row]), true);

process.exit(failed ? 1 : 0);
