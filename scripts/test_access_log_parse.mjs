import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'logs.js'), 'utf8');
const start = src.indexOf('function parseLogLine(');
const fn = src.slice(start, src.indexOf('\n}\n', start) + 3);
const parse = new Function('_lgParseDur', '_lgHostOnly', '_fmtLogDuration', fn + '\nreturn parseLogLine;')(
    s => parseFloat(s), s => s, s => s);

let failures = 0;
function check(label, got, want) {
    if (JSON.stringify(got) !== JSON.stringify(want)) {
        failures++;
        console.error(`FAIL ${label}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
    }
}

function line({ request = 'GET /a HTTP/1.1', referer = '-', agent = 'curl/8', router = 'web@file', tail = '' } = {}) {
    return `10.0.0.1 - - [10/Nov/2009:23:00:00 +0000] "${request}" 200 12 "${referer}" "${agent}" 1 "${router}" "http://127.0.0.1:8080" 5ms${tail}`;
}

function full(label, raw, path = '/a', router = 'web@file') {
    const e = parse(raw) || {};
    check(label, [e.format, e.path, e.status, e.size, e.router, e.serviceUrl, e.duration],
        ['clf', path, 200, '12', router, 'http://127.0.0.1:8080', '5ms']);
}

full('a plain line', line());
full('an escaped quote in the user agent', line({ agent: 'foo \\" bar' }));
full('an unescaped quote in the user agent', line({ agent: 'foo " bar' }));
full('a user agent ending in a backslash', line({ agent: 'foo\\' }));
full('an escaped quote in the referer', line({ referer: 'http://x/\\"y' }));
full('an escaped quote in the path', line({ request: 'GET /a\\"b HTTP/1.1' }), '/a\\"b');
full('a request without a protocol', line({ request: 'GET /a' }));
full('a trailing carriage return', line({ tail: '\r' }));
full('a user agent that imitates the end of a line', line({ agent: 'x" 1 "fake@file" "http://evil" 1ms' }));
check('a route that matched nothing', parse(line({ router: '-' })).router, '');

const generic = parse('10.0.0.1 - - [10/Nov/2009:23:00:00 +0000] "GET /a HTTP/1.1" 200 12 "-" "foo \\" bar"');
check('a generic common log line', [generic.format, generic.path, generic.status], ['genericclf', '/a', 200]);

const json = parse(JSON.stringify({ RequestMethod: 'GET', RequestPath: '/a', DownstreamStatus: 200, TLSVersion: '1.3', TLSCurve: 'X25519MLKEM768' }));
check('a json line with the TLS curve', [json.format, json.tls, json.tlsCurve], ['json', '1.3', 'X25519MLKEM768']);
check('a json line without the TLS curve', parse(JSON.stringify({ RequestMethod: 'GET', RequestPath: '/a', DownstreamStatus: 200 })).tlsCurve, '');
check('a common log line has no TLS curve', parse(line()).tlsCurve, '');

const began = Date.now();
for (let i = 0; i < 50; i++) {
    parse(`10.0.0.1 - - [10/Nov/2009:23:00:00 +0000] "GET /${'a'.repeat(4000)} HTTP/1.1" 200 12 "${'" 1 '.repeat(1500)}" "x"`);
}
check('hostile lines stay fast', Date.now() - began < 2000, true);

if (failures) process.exit(1);
console.log('ok');
