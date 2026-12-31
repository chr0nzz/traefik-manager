import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'certs.js'), 'utf8');
let fails = 0;
const check = (ok, label, got) => { if (!ok) { fails++; console.error('FAIL', label, JSON.stringify(got)); } };
const esc = s => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
const fill = (s, v, f) => String(s).replace(/\{(\w+)\}/g, (_m, k) => { const x = (v || {})[k]; return x && x.html ? x.html : f(x); });

const nodes = new Map(), focused = [];
const node = (kind, id) => { const key = kind + id; if (!nodes.has(key)) nodes.set(key, { innerHTML: '', querySelector: () => null, querySelectorAll: () => [], contains: () => false, textContent: '', get disabled() { return this.aria === 'true'; }, setAttribute(_k, v) { this.aria = v; }, focus() { focused.push(id); }, getAttribute: () => id }); return nodes.get(key); };
let ids = [''];
const box = { innerHTML: '', scrollIntoView() {}, querySelectorAll: q => ids.map(id => node(q, id)) };
const asked = [];
let tab = '';
const c = vm.createContext({
    Map, Number, String, Array, URLSearchParams, window: { TM_LOCALE: 'de' }, document: { activeElement: null, getElementById: id => (id === 'pqReady' ? box : null) }, _agentList: [], _activeAgent: null,
    t: (s, v) => fill(s, v, String), th: (s, v) => fill(s, v, esc), tc: (_c, s) => s, thc: (_c, s) => s, tn: (a, b, n, v) => fill(n === 1 ? a : b, v, String), thn: (a, b, n, v) => fill(n === 1 ? a : b, v, esc), tmHtml: html => ({ html }),
    tmNumber: String, tmDate: d => 'D' + String(d).slice(0, 10), pctText: (n, all) => Math.round(n / all * 100) + '%', _esc: esc, _tlsSrv: () => '', switchTab: x => { tab = x; }, _errText: async r => r.text, _netErrText: () => 'lost',
    fetch: url => new Promise((ok, no) => asked.push({ url, ok, no })),
});
vm.runInContext(src.slice(src.indexOf('const _pqr = {')), c);
const tick = () => new Promise(r => setTimeout(r, 2));
const none = { list: [], all: 0 };
const answer = (more = {}) => ({ ok: true, result: 'ready', reasons: [], version: { version: '3.8.3', known: true, default: true, strict: ['X25519MLKEM768'], logsCurve: true }, period: { from: '2027-01-01', to: '2027-01-11', days: 10, requests: 4000, pq: 4000, classic: 0 },
    profiles: [{ name: 'default', state: 'default', routes: { list: ['web@file'], all: 1 } }], conflicts: [], classic: [], quiet: none, hidden: { tcp: none, unlogged: none, passthrough: none }, backends: [], clients: { checked: '2026-12-30', list: [{ name: 'curl', since: 'x', source: 'y' }] },
    limits: { days: 7, requests: 200, perRoute: 20 }, ...more });
const html = more => c._pqrHtml(answer(more));

const ready = html();
check(ready.includes('pqr-ready') && ready.includes('on 10 different days') && ready.includes('4000 encrypted requests since D2027-01-01, 100%'), 'ready names its days and requests', ready);
for (const result of ['ready', 'unused_routes', 'not_ready', 'cannot_tell']) check(html({ result }).includes('What this does not prove:') && html({ result }).includes('can still be locked out'), `${result} says what it does not prove`, result);
check(html({ result: 'anything' }).includes('pqr-cannot_tell') && html({ result: undefined }).includes('Cannot tell'), 'an unknown result is never ready', '');
const bad = html({ result: 'not_ready', reasons: [{ code: 'few', stops: false, text: 'too few' }, { code: 'classic', stops: true, text: '3 requests <b>', routers: { list: ['tv@docker'], all: 60 } }], classic: [{ router: 'tv@docker', classic: 3, requests: 9, lastClassic: '2027-01-10' }],
    conflicts: [{ host: 'w.test', entryPoint: 'websecure', routes: [{ router: 'a@file', profile: 'default' }, { router: 'b@file', profile: 'strict' }] }], quiet: { list: ['q@file'], all: 1 }, hidden: { tcp: { list: ['db@file'], all: 1 }, unlogged: none, passthrough: none }, backends: [{ name: 'old', kind: 'http', state: 'classic' }] });
check(bad.includes('3 requests &lt;b&gt;: <code>tv@docker</code> and 59 more') && bad.includes('3 of 9 requests') && bad.includes('Last seen D2027-01-10') && bad.includes('w.test') && bad.includes('Fewer than 20 requests in the log: <code>q@file</code>') && bad.includes('TCP routes') && bad.includes('HTTP <span'), 'the details', bad);
check(bad.indexOf('3 requests') < bad.indexOf('Not known yet either:') && bad.indexOf('Not known yet either:') < bad.indexOf('too few'), 'what has to change comes first', bad);
check((bad.match(/<details/g) || []).length === (bad.match(/<summary>/g) || []).length && !/<details[^>]*open/.test(bad), 'details open with the keyboard and start closed', '');
const evil = '"><img src=x onerror=1>';
const hostile = html({ result: 'not_ready', reasons: [{ text: evil, routers: { list: [evil], all: 1 } }], classic: [{ router: evil, classic: evil, requests: 1, lastClassic: evil }], conflicts: [{ host: evil, routes: [{ router: evil, profile: evil }] }], profiles: [{ name: evil, state: evil, routes: { list: [evil], all: 1 } }],
    backends: [{ name: evil, kind: evil, state: evil }], clients: { checked: evil, list: [{ name: evil, since: evil, source: evil }] }, version: { version: evil, known: true, strict: [] }, quiet: { list: [evil], all: 1 } });
check(!hostile.includes('<img'), 'hostile names stay text', hostile.match(/.{40}<img.{20}/));

const almost = html({ result: 'unused_routes', reasons: [{ code: 'quiet', text: 'Nobody used these', routers: { list: ['new@file'], all: 1 } }] });
check(almost.includes('Open them once with every device') && almost.includes('pqr-unused_routes') && almost.includes('Nothing speaks against it, except:') && almost.includes('new@file') && !almost.includes('pqr-ready') && !almost.includes('Every encrypted'), 'routes nobody used are a result of their own', almost);
const noted = html({ notes: [{ code: 'part', text: 'Only a part <x>', since: '2027-01-05T00:00:00Z' }, { code: 'static', text: 'Not known' }], stray: { requests: 12, classic: 9 } });
check(noted.includes('Only a part &lt;x&gt; (since D2027-01-05)') && noted.includes('Not known</p>') && noted.includes('12 requests matched no route, 9 of them') && !ready.includes('pqr-note'), 'what the result does not cover is said', noted);
check(!html({ period: { from: '', requests: 5, pq: 5 } }).includes('Counted:'), 'no share without a date', '');

const run = async () => {
    c._agentList = [{ id: 'a1', name: 'edge' }, { id: 'a2', name: 'dead' }];
    ids = ['', 'a1', 'a2'];
    c.pqReadyDraw();
    check((box.innerHTML.match(/pqr-server/g) || []).length === 3 && box.innerHTML.includes('>edge<') && asked.length === 0, 'one block per server, nothing is asked by itself', asked);
    c.document.activeElement = { closest: () => ({ dataset: { pqr: 'a1' } }) };
    c.pqReadyDraw();
    c.document.activeElement = null;
    c.pqReadyDraw();
    check(focused.join() === 'a1', 'a redraw keeps the focus on the button', focused);
    const body = id => node('[data-pqr-body]', id).innerHTML, button = id => node('[data-pqr]', id);
    c.pqReadyCheck('a2');
    c.pqReadyCheck('a2');
    c.pqReadyCheck('');
    check(asked.length === 2 && asked[0].url === '/api/readiness?lang=de&server=a2' && asked[1].url === '/api/readiness?lang=de' && button('a2').disabled && !button('a1').disabled, 'one call per block', asked.map(a => a.url));
    asked[1].ok({ ok: true, json: async () => answer() });
    await tick();
    check(body('').includes('pqr-ready') && body('a2').includes('Checking') && body('a1') === '', 'a server that does not answer keeps only its own block waiting', body('a2'));
    asked[0].ok({ ok: false, text: 'Cannot reach agent <x>' });
    await tick();
    check(body('a2').includes('Cannot reach agent &lt;x&gt;') && body('').includes('pqr-ready') && !button('a2').disabled, 'and says why', body('a2'));
    c.pqReadyCheck('a1');
    c.pqReadyReset();
    asked[2].ok({ ok: true, json: async () => answer() });
    await tick();
    check(['', 'a1', 'a2'].every(id => body(id) === '' && !button(id).disabled), 'a switch clears every block, and late answers are dropped', body('a1'));
    c.pqReadyOpen();
    check(tab === 'tls' && asked.at(-1).url === '/api/readiness?lang=de', 'the cards open the check of the server on screen', [tab, asked.at(-1).url]);
    asked.at(-1).ok({ ok: true, json: async () => ({ ok: true }) });
    await tick();
    check(body('').includes('The check failed'), 'an answer nobody expects is no result', body(''));
    if (fails) process.exit(1);
    console.log('readiness page: all checks passed');
};
run();
