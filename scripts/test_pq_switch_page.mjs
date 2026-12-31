import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'certs.js'), 'utf8');
let fails = 0;
const check = (ok, label, got) => { if (!ok) { fails++; console.error('FAIL', label, JSON.stringify(got)?.slice(0, 900)); } };
const esc = s => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
const fill = (s, v, f) => String(s).replace(/\{(\w+)\}/g, (_m, k) => { const x = (v || {})[k]; return x && x.html ? x.html : f(x); });
const nodes = new Map();
const node = (kind, id) => { const key = kind + id; if (!nodes.has(key)) nodes.set(key, { innerHTML: '', textContent: '', setAttribute() {}, focus() {}, querySelector: () => null, getAttribute: () => id }); return nodes.get(key); };
const box = { innerHTML: '', scrollIntoView() {}, querySelectorAll: q => ['', 'a1'].map(id => node(q, id)) };
const calls = [];
let answers = [], redraws = 0;
const c = vm.createContext({
    Map, Set, Number, String, Array, Promise, JSON, URLSearchParams, setTimeout, window: { TM_LOCALE: 'de' }, location: { hostname: 'tm.test' },
    document: { activeElement: null, getElementById: id => (id === 'pqReady' ? box : null), querySelector: () => ({ content: 'tok' }) }, _agentList: [{ id: 'a1', name: '<b>edge</b>' }],
    t: (s, v) => fill(s, v, String), th: (s, v) => fill(s, v, esc), tc: (_c, s) => s, thc: (_c, s) => s, tn: (a, b, n, v) => fill(n === 1 ? a : b, v, String), thn: (a, b, n, v) => fill(n === 1 ? a : b, v, esc), tmHtml: html => ({ html }),
    tmNumber: String, tmDate: String, pctText: () => '', _esc: esc, _tlsSrv: () => '', switchTab() {}, refreshTlsOptionsTab: async () => { redraws++; }, _errText: async r => r.text, _netErrText: (_e, s) => s, showToast() {},
    fetch: async (url, init) => { calls.push({ url, ...(init || {}) }); const next = answers.shift(); if (next === undefined) throw new Error('nobody'); if (next.fail) return { ok: false, text: next.fail }; return { ok: true, json: async () => next }; },
});
vm.runInContext(src.slice(src.indexOf('const _pqr = {')) + '\n_pqs.wait = 0; globalThis.pq = { _pqr, _pqs, _pqsHtml, _pqsReady, _pqsAct, _pqsSet, _pqsLook, _pqsSave, _pqsAfter, pqReadyReset };', c);
const { pq } = c;
const names = (...list) => ({ list, all: list.length });
const plan = (more = {}) => ({ ok: true, state: 'off', offer: true, reasons: [], version: '3.8.3', names: ['X25519MLKEM768'], file: 'tls.yml', files: ['tls.yml', 'b.yml'], made: false, remains: false, seen: 'abc', yaml: 'tls: x', result: 'ready', classic: 0, period: {}, conflicts: [],
    changes: [{ file: 'tls.yml', lines: [{ kind: ' ', text: 'tls:' }, { kind: 'gap', text: '' }, { kind: '+', text: '  minVersion: VersionTLS13' }, { kind: '-', text: '  a: <img src=x>' }] }], covered: names('app@file'), apart: names(), passthrough: names(), link: null, errors: [],
    own: { state: 'keep', hosts: ['tm.test'], routes: ['tm@file'], label: '', why: '', locksOut: false }, ...more });
const html = (p, now = {}) => pq._pqsHtml('', { plan: p, choice: { keep: true, file: '' }, ticks: {}, ...now });
const off = text => /data-pqs="on" aria-disabled="true"/.test(text);

const run = async () => {
    check(pq._pqsHtml('', {}).includes('data-pqs="look"') && !pq._pqsHtml('', {}).includes('data-pqs="on"'), 'nothing can be switched before looking', '');
    const ready = html(plan());
    check(!off(ready) && ready.includes('data-pqs="on"') && !ready.includes('data-pqs-set="accept"'), 'ready needs no extra step', ready);
    check(ready.includes('<code dir="ltr">tls.yml</code>') && ready.includes('<code>minVersion</code>') && ready.includes('<code>curvePreferences</code>'), 'the way back names the file and the two lines', ready);
    check(ready.includes('pqs-add">+   minVersion') && ready.includes('&lt;img') && !ready.includes('<img') && ready.includes('dir="ltr"'), 'the change is shown as text', ready);
    check(/data-pqs-set="keep" checked/.test(ready), 'the own route is ticked', ready);
    for (const result of ['not_ready', 'cannot_tell', 'unused_routes']) {
        const p = plan({ result });
        check(off(html(p)) && html(p).includes('data-pqs-set="accept"') && !off(html(p, { ticks: { accept: true } })), `${result} needs the tick`, result);
    }
    const out = plan({ own: { ...plan().own, state: 'blocked', locksOut: true, why: 'It is <i>docker</i>', label: 'traefik.x=1' } });
    check(off(html(out)) && html(out).includes('traefik.x=1') && html(out).includes('&lt;i&gt;') && !/data-pqs-set="keep"/.test(html(out)) && !off(html(out, { ticks: { lockout: true } })), 'no tick for the own route where it cannot work, but one more confirmation', html(out));
    const none = html(plan({ own: { state: 'none', hosts: [], routes: [], label: '', why: '', locksOut: false } }));
    check(none.includes('no route to tm.test') && !none.includes('data-pqs-set="keep"'), 'no own route is said', none);
    check(html(plan({ own: { ...plan().own, signIn: 'id.test' } })).includes('sign in through id.test') && !ready.includes('sign in through'), 'a sign-in behind the same Traefik', '');
    const no = html(plan({ offer: false, reasons: [{ code: 'two_files', text: 'In two <files>' }], changes: [] }));
    check(!no.includes('data-pqs="on"') && no.includes('In two &lt;files&gt;') && no.includes('data-pqs="copy"') && no.includes('two of them can stop every route'), 'not offered: the reason and the YAML', no);
    check(html(plan({ made: true })).includes('data-pqs-set="file"') && !ready.includes('data-pqs-set="file"'), 'the file can be chosen for a new profile only', '');
    for (const state of ['changed', 'by_hand']) {
        const p = plan({ state });
        check(/data-pqs="off" aria-disabled="true"/.test(html(p)) && /data-pqs="off" aria-disabled="false"/.test(html(p, { ticks: { force: true } })), `${state} asks first`, html(p));
    }
    check(/data-pqs="off" aria-disabled="false"/.test(html(plan({ state: 'on' }))) && !html(plan({ state: 'on' })).includes('data-pqs="on"'), 'on offers the way back', '');
    check(html(plan({ remains: true })).includes('half saved'), 'leftovers are said', '');
    check(html(plan({ link: { host: 'edge.test', pq: 'refused' } })).includes('may lose this agent') && html(plan({ link: { host: 'edge.test', pq: 'accepted' } })).includes('1.17'), 'the address of the agent', '');
    check(pq._pqsHtml('a1', { plan: plan(), choice: { keep: true }, ticks: {} }).includes('&lt;b&gt;edge&lt;/b&gt;'), 'names of servers are text', '');

    const seen = (more = {}) => ({ ok: true, after: { known: true, errors: [], taken: 'unknown', classic: 'unknown', pq: 'unknown', ...more } });
    const after = async (on, list, p = plan()) => { answers = list; return (await pq._pqsAfter('', on, p, pq._pqr.seq)).state; };
    const six = x => Array(6).fill(x);
    for (const [label, on, list, want] of [
        ['own route took its profile', true, [seen({ taken: 'yes' })], 'taken'], ['classic refused', true, [seen({ classic: 'refused', pq: 'accepted' })], 'taken'], ['late', true, [seen({ taken: 'no' }), seen({ taken: 'yes' })], 'taken'],
        ['still classic', true, six(seen({ classic: 'accepted', pq: 'accepted' })), 'not_taken'], ['own route without its profile', true, six(seen({ taken: 'no', classic: 'refused' })), 'not_taken'],
        ['nobody is served', true, six(seen({ classic: 'refused', pq: 'refused' })), 'broken'], ['a route with an error', true, six(seen({ taken: 'yes', errors: [{ router: 'x', error: 'bad' }] })), 'broken'],
        ['nothing to test', true, six(seen()), 'unknown'], ['Traefik is silent', true, six(seen({ known: false, taken: 'yes' })), 'unknown'], ['the page is out', true, [], 'lost'], ['back', false, [seen({ classic: 'accepted' })], 'taken'], ['back, still refused', false, six(seen({ classic: 'refused' })), 'not_taken'],
    ]) check(await after(on, list) === want, label, want);
    check(await after(true, six(seen({ taken: 'yes', errors: [{ router: 'x', error: 'old' }] })), plan({ errors: [{ router: 'x', error: 'old' }] })) === 'taken', 'an error from before is not blamed on the change', '');
    check(pq._pqsHtml('', { plan: plan(), choice: { keep: true }, after: { state: 'lost', on: true, file: 'tls.yml', errors: [] } }).split('The way back without this page').length === 3, 'a lost page says the way back at the top', '');

    pq._pqr.servers.set('', { data: {} });
    pq._pqs.set('', {});
    calls.length = 0;
    answers = [plan({ result: 'not_ready' })];
    await pq._pqsLook('', {});
    check(calls[0].url.includes('hostname=tm.test') && calls[0].url.includes('keep=1') && !calls[0].url.includes('server='), 'looking', calls);
    await pq._pqsSave('', true);
    check(calls.length === 1, 'without the tick nothing is sent', calls.length);
    pq._pqsSet('', 'accept', true);
    answers = [{ ok: true }, seen({ taken: 'yes' }), plan({ state: 'on' })];
    await pq._pqsSave('', true);
    const sent = JSON.parse(calls[1].body);
    check(sent.on === true && sent.seen === 'abc' && sent.accept === 'not_ready' && sent.keep === true && sent.server === '' && calls[1].headers['X-CSRF-Token'] === 'tok' && redraws === 1, 'one server, with what was seen', sent);
    check(pq._pqs.get('').plan.state === 'on' && pq._pqs.get('').after.state === 'taken', 'and says how it went', pq._pqs.get(''));
    answers = [{ fail: 'No <way>' }];
    pq._pqs.set('', { plan: plan(), choice: { keep: true }, ticks: {} });
    await pq._pqsSave('', true);
    check(node('[data-pqs-body]', '').innerHTML.includes('No &lt;way&gt;'), 'a refusal is shown', node('[data-pqs-body]', '').innerHTML);
    let give;
    c.fetch = () => new Promise(r => { give = r; });
    pq._pqs.set('a1', {});
    const late = pq._pqsLook('a1', {});
    pq.pqReadyReset();
    give({ ok: true, json: async () => plan() });
    await late;
    check(pq._pqs.size === 0, 'a server switch clears it, a late answer is dropped', pq._pqs.size);
    if (fails) process.exit(1);
    console.log('post-quantum only switch: all checks passed');
};
run();
