import { readFileSync } from 'node:fs';
import { i18nPrelude } from './i18n_test_prelude.mjs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'settings.js'), 'utf8');

const listSrc = src.split('const TRAEFIK_ADVISORIES = ')[1]?.split('\n];')[0];
if (!listSrc) {
    console.error('could not find TRAEFIK_ADVISORIES in static/js/settings.js');
    process.exit(1);
}
const ADVISORIES = new Function(i18nPrelude() + '\nreturn ' + listSrc + '\n];')();

const parts = v => {
    const m = String(v || '').match(/(\d+)\.(\d+)\.(\d+)/);
    return m ? [+m[1], +m[2], +m[3]] : null;
};
const shown = v => {
    const hit = ADVISORIES.find(a => a.affected(parts(v)));
    return hit ? hit.id : null;
};

const GHSA = 'GHSA-rf44-j88r-hh8c';
const CVE  = 'CVE-2026-39858';
const CRIT = 'CVE-2026-88007';
const NEGO = 'GHSA-qm9f-w54v-q2qh';
const FAPOOL = 'GHSA-hrpp-p4fc-wwf8';
const FPRACE = 'GHSA-ww7c-q3mv-xx22';
const NEGLEAK = 'GHSA-xv5x-242w-7hf7';
const SNI = 'GHSA-fh26-gfpp-7xxx';
const BROTLI = 'GHSA-3rh5-223h-cpwr';
const TDOT = 'GHSA-9657-c2gv-wjpj';
const REDACT = 'GHSA-42x2-976f-ph52';
const TLSHS = 'GHSA-7vpc-68c2-vjw4';
const AENC = 'GHSA-jh7r-pf92-7jp8';
const NGINX = 'GHSA-h7j7-gm2j-mq6j';
const CAFILE = 'GHSA-m3gr-xf9r-m4pm';
const WASM = 'GHSA-mr26-95m4-7g93';
const XNS = 'GHSA-wggr-xpvg-397w';
const TLSPTR = 'GHSA-h422-c34x-hh7w';

const cases = [
    ['2.11.56', CRIT, 'last affected 2.x, critical HTTP/3 advisory outranks the rest'],
    ['2.11.57', NEGO, 'last 2.x hit by the 2.11.58 advisories'],
    ['2.11.58', FAPOOL, 'last 2.x hit only by the 2.11.60 advisory'],
    ['2.11.59', FAPOOL, 'last 2.x before the ForwardAuth pool fix'],
    ['2.11.60', NEGLEAK, 'last 2.x before the Negotiate transport leak fix'],
    ['2.11.61', TLSHS, 'last 2.x past the Negotiate leak is hit by the TLS handshake advisory, which outranks the medium ones'],
    ['2.11.63', TLSHS, 'last 2.x before the trailing-dot TLS options fix'],
    ['2.11.64', TLSHS, '2.11.64 is hit by the December advisories'],
    ['2.11.66', TLSHS, 'last 2.x before the TLS handshake fix'],
    ['2.11.67', null, 'patched 2.x'],
    ['3.7.12',  CRIT, 'last 3.x hit by the critical one'],
    ['3.7.13',  NEGO, 'last 3.x hit by the 3.7.14 advisories'],
    ['3.7.14',  FAPOOL, 'first 3.x past the 3.7.14 advisories is still hit by the ForwardAuth pool'],
    ['3.7.15',  FAPOOL, 'last 3.x before the ForwardAuth pool fix'],
    ['3.7.16',  NEGLEAK, 'last 3.x before the Negotiate transport leak fix'],
    ['3.7.17',  BROTLI, 'first 3.x past the Negotiate leak is still hit by the Brotli advisory, which outranks the two medium ones'],
    ['3.7.19',  BROTLI, 'last 3.x before the 3.7.20 advisories'],
    ['3.7.20',  TLSHS, '3.7.20 is hit by the December advisories'],
    ['3.7.22',  TLSHS, 'last 3.7 before the TLS handshake fix'],
    ['3.7.23',  null, 'current 3.7 is clean'],
    ['3.8.0',   TLSHS, '3.8.0 is hit by the December advisories'],
    ['3.8.2',   TLSHS, 'last 3.8 before the TLS handshake fix'],
    ['3.8.3',   null, 'current 3.8 is clean'],
    ['4.0.0',   null, 'later major is clean'],
    ['3.0.0',   CRIT, 'every 3.x before 3.7.13 is hit by the critical one'],
    ['2.10.9',  'CVE-2026-88009', '2.x below 2.11 is only hit by the rootless-target advisory'],
];

const only = (v, id) => ADVISORIES.filter(a => a.affected(parts(v))).map(a => a.id).includes(id);
const rangeChecks = [
    ['3.1.9',  'CVE-2026-88004', false, 'trailer bypass starts at 3.2.0'],
    ['3.2.0',  'CVE-2026-88004', true,  'trailer bypass starts at 3.2.0'],
    ['3.4.1',  'CVE-2026-88008', false, 'h2c smuggling starts at 3.4.2'],
    ['3.4.2',  'CVE-2026-88008', true,  'h2c smuggling starts at 3.4.2'],
    ['2.11.25','CVE-2026-88008', false, 'h2c smuggling starts at 2.11.26'],
    ['2.11.26','CVE-2026-88008', true,  'h2c smuggling starts at 2.11.26'],
    ['3.6.10', 'CVE-2026-88010', false, 'basic auth oracle starts at 3.6.11'],
    ['3.6.11', 'CVE-2026-88010', true,  'basic auth oracle starts at 3.6.11'],
    ['3.7.11', GHSA,             true,  'the dot-alias advisory still applies below 3.7.12'],
    ['3.7.12', GHSA,             false, 'the dot-alias advisory is fixed in 3.7.12'],
    ['3.6.13', CVE,              true,  'the underscore-alias CVE still applies below 3.6.14'],
    ['3.1.9',  'GHSA-53qr-784g-cj35', false, 'FastProxy identity leak starts at 3.2.0'],
    ['3.2.0',  'GHSA-53qr-784g-cj35', true,  'FastProxy identity leak starts at 3.2.0'],
    ['3.7.13', 'GHSA-53qr-784g-cj35', true,  'FastProxy identity leak is fixed in 3.7.14'],
    ['3.7.14', 'GHSA-53qr-784g-cj35', false, 'FastProxy identity leak is fixed in 3.7.14'],
    ['2.10.9', NEGO,                  false, 'Negotiate pool advisory starts at 2.11.0'],
    ['2.11.0', NEGO,                  true,  'Negotiate pool advisory starts at 2.11.0'],
    ['3.7.13', 'GHSA-cw35-4q88-3rmp', true,  'sticky round tripper keying is fixed in 3.7.14'],
    ['3.7.14', 'GHSA-cw35-4q88-3rmp', false, 'sticky round tripper keying is fixed in 3.7.14'],
    ['3.7.13', 'GHSA-mhjw-hmjv-p99x', true,  'HTTP/2 sticky write race is fixed in 3.7.14'],
    ['3.7.14', 'GHSA-mhjw-hmjv-p99x', false, 'HTTP/2 sticky write race is fixed in 3.7.14'],
    ['2.11.57','GHSA-2272-4vv8-65ww', true,  'negated Host mTLS bypass is fixed in 2.11.58'],
    ['2.11.58','GHSA-2272-4vv8-65ww', false, 'negated Host mTLS bypass is fixed in 2.11.58'],
    ['3.7.12', 'GHSA-2272-4vv8-65ww', true,  'negated Host mTLS bypass is fixed in 3.7.13'],
    ['3.7.13', 'GHSA-2272-4vv8-65ww', false, 'negated Host mTLS bypass is fixed in 3.7.13'],
    ['2.10.9', FAPOOL, true,  'ForwardAuth pool leak has no lower bound on 2.x'],
    ['3.0.0',  FAPOOL, true,  'ForwardAuth pool leak starts at 3.0.0'],
    ['3.7.15', FPRACE, false, 'FastProxy upgrade race is fixed in 3.7.15'],
    ['3.7.14', FPRACE, true,  'FastProxy upgrade race is fixed in 3.7.15'],
    ['3.1.9',  FPRACE, false, 'FastProxy upgrade race starts at 3.2.0'],
    ['3.2.0',  FPRACE, true,  'FastProxy upgrade race starts at 3.2.0'],
    ['2.11.59',FPRACE, false, 'v2 has no FastProxy'],
    ['2.11.57',NEGLEAK, false, 'Negotiate transport leak starts at 2.11.58'],
    ['2.11.58',NEGLEAK, true,  'Negotiate transport leak starts at 2.11.58'],
    ['2.11.61',NEGLEAK, false, 'Negotiate transport leak is fixed in 2.11.61'],
    ['3.7.13', NEGLEAK, false, 'Negotiate transport leak starts at 3.7.14'],
    ['3.7.14', NEGLEAK, true,  'Negotiate transport leak starts at 3.7.14'],
    ['3.7.17', NEGLEAK, false, 'Negotiate transport leak is fixed in 3.7.17'],
    ['3.6.20', NEGLEAK, false, 'Negotiate transport leak does not reach 3.6'],
    ['3.0.0',  SNI,     true,  'SNI check bypass covers every 3.x before 3.7.14'],
    ['3.7.13', SNI,     true,  'SNI check bypass is fixed in 3.7.14'],
    ['3.7.14', SNI,     false, 'SNI check bypass is fixed in 3.7.14'],
    ['2.11.57',SNI,     true,  'SNI check bypass is fixed in 2.11.58'],
    ['2.11.58',SNI,     false, 'SNI check bypass is fixed in 2.11.58'],
    ['3.0.0',  BROTLI,  true,  'Brotli memory exhaustion covers every 3.x before 3.7.20'],
    ['3.7.19', BROTLI,  true,  'Brotli memory exhaustion is fixed in 3.7.20'],
    ['3.7.20', BROTLI,  false, 'Brotli memory exhaustion is fixed in 3.7.20'],
    ['2.11.63',BROTLI,  false, 'v2 has no Brotli compression'],
    ['3.7.19', REDACT,  true,  'provider credential redaction is fixed in 3.7.20'],
    ['3.7.20', REDACT,  false, 'provider credential redaction is fixed in 3.7.20'],
    ['2.11.63',REDACT,  false, 'v2 has none of the unredacted options'],
    ['3.7.19', TDOT,    true,  'trailing-dot TLS options bypass is fixed in 3.7.20'],
    ['3.7.20', TDOT,    false, 'trailing-dot TLS options bypass is fixed in 3.7.20'],
    ['2.0.0',  TDOT,    true,  'trailing-dot TLS options bypass covers all of v2 before 2.11.64'],
    ['2.11.64',TDOT,    false, 'trailing-dot TLS options bypass is fixed in 2.11.64'],
    ['3.8.0',  TDOT,    false, '3.8.0 is patched'],
    ['3.0.1',  AENC,    false, 'Accept-Encoding parsing starts at 3.0.2'],
    ['3.0.2',  AENC,    true,  'Accept-Encoding parsing starts at 3.0.2'],
    ['3.7.22', AENC,    true,  'Accept-Encoding parsing is fixed in 3.7.23'],
    ['3.7.23', AENC,    false, 'Accept-Encoding parsing is fixed in 3.7.23'],
    ['3.8.2',  AENC,    true,  'Accept-Encoding parsing is fixed in 3.8.3'],
    ['3.8.3',  AENC,    false, 'Accept-Encoding parsing is fixed in 3.8.3'],
    ['2.11.66',AENC,    false, 'v2 is not hit by the Accept-Encoding advisory'],
    ['3.4.9',  NGINX,   false, 'Ingress NGINX auth-url bypass starts at 3.5.0'],
    ['3.5.0',  NGINX,   true,  'Ingress NGINX auth-url bypass starts at 3.5.0'],
    ['3.8.3',  NGINX,   false, 'Ingress NGINX auth-url bypass is fixed in 3.8.3'],
    ['2.0.0',  TLSHS,   true,  'TLS handshake advisory covers all of v2 before 2.11.67'],
    ['2.11.67',TLSHS,   false, 'TLS handshake advisory is fixed in 2.11.67'],
    ['3.7.23', TLSHS,   false, 'TLS handshake advisory is fixed in 3.7.23'],
    ['2.4.9',  CAFILE,  false, 'CA file advisory starts at 2.4.10'],
    ['2.4.10', CAFILE,  true,  'CA file advisory starts at 2.4.10'],
    ['2.11.65',CAFILE,  false, 'CA file advisory is fixed in 2.11.65'],
    ['3.7.20', CAFILE,  true,  'CA file advisory is fixed in 3.7.21'],
    ['3.7.21', CAFILE,  false, 'CA file advisory is fixed in 3.7.21'],
    ['3.8.0',  CAFILE,  true,  'CA file advisory is fixed in 3.8.1'],
    ['3.8.1',  CAFILE,  false, 'CA file advisory is fixed in 3.8.1'],
    ['3.6.20', WASM,    false, 'WASM mount advisory starts at 3.7.0'],
    ['3.7.0',  WASM,    true,  'WASM mount advisory starts at 3.7.0'],
    ['3.8.1',  WASM,    false, 'WASM mount advisory is fixed in 3.8.1'],
    ['2.11.45',XNS,     false, 'cross-provider namespaces advisory starts at 2.11.46'],
    ['2.11.46',XNS,     true,  'cross-provider namespaces advisory starts at 2.11.46'],
    ['3.7.0',  XNS,     false, 'cross-provider namespaces advisory starts at 3.7.1'],
    ['3.7.1',  XNS,     true,  'cross-provider namespaces advisory starts at 3.7.1'],
    ['3.8.0',  XNS,     true,  'cross-provider namespaces advisory is fixed in 3.8.1'],
    ['2.11.49',TLSPTR,  false, 'shared TLS option advisory starts at 2.11.50'],
    ['2.11.50',TLSPTR,  true,  'shared TLS option advisory starts at 2.11.50'],
    ['3.7.4',  TLSPTR,  false, 'shared TLS option advisory starts at 3.7.5'],
    ['3.7.5',  TLSPTR,  true,  'shared TLS option advisory starts at 3.7.5'],
    ['3.7.21', TLSPTR,  false, 'shared TLS option advisory is fixed in 3.7.21'],
];

let failed = 0;
for (const [version, want, why] of cases) {
    const got = shown(version);
    if (got !== want) {
        console.error(`FAIL v${version} (${why}): expected ${want || 'no advisory'}, got ${got || 'no advisory'}`);
        failed++;
    }
}

for (const [version, id, want, why] of rangeChecks) {
    const got = only(version, id);
    if (got !== want) {
        console.error(`FAIL v${version} ${id} (${why}): expected ${want ? 'affected' : 'clean'}, got ${got ? 'affected' : 'clean'}`);
        failed++;
    }
}

const crit = ADVISORIES.find(a => a.id === CRIT);
if (!crit) { console.error(`FAIL ${CRIT} is missing`); failed++; }
else if (!/3\.7\.13/.test(crit.fixedIn || '')) { console.error('FAIL the critical advisory must name v3.7.13'); failed++; }
if (ADVISORIES[0].id !== CRIT) { console.error('FAIL the critical advisory must be first so it wins the popup'); failed++; }

const ghsa = ADVISORIES.find(a => a.id === GHSA);
if (!ghsa) { console.error(`FAIL ${GHSA} is missing`); failed++; }
else {
    if (!ghsa.forwardAuthRelated) { console.error('FAIL the advisory must be flagged forwardAuthRelated'); failed++; }
    if (!/3\.7\.12/.test(ghsa.fixedIn || '')) { console.error('FAIL fixedIn must name v3.7.12'); failed++; }
    if (!/^https:\/\/github\.com\/traefik\/traefik\/security\/advisories\//.test(ghsa.url || '')) {
        console.error('FAIL advisory url must point at the GitHub advisory'); failed++;
    }
}

for (const a of ADVISORIES) {
    if (!/v\d+\.\d+\.\d+/.test(a.fixedIn || '')) {
        console.error(`FAIL ${a.id} has no fixedIn, so the UI cannot say which release to move to`);
        failed++;
    }
}

if (failed) { console.error(`${failed} advisory check(s) failed`); process.exit(1); }
console.log(`ok - ${cases.length} version boundaries, ${rangeChecks.length} range edges and the field checks`);
