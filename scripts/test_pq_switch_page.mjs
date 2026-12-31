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
const node = (kind, id) => { const key = kind + id; if (!nodes.has(key)) nodes.set(key, { innerHTML: '', textContent: '', setAttribute() {}, focus() {}, querySelector: () => null, querySelectorAll: () => [], contains: () => false, getAttribute: () => id }); return nodes.get(key); };
const box = { innerHTML: '', scrollIntoView() {}, querySelectorAll: q => ['', 'a1'].map(id => node(q, id)) };
const calls = [];
let answers = [], redraws = 0, lost = false, comeBack = () => {};
const c = vm.createContext({
    Map, Set, Number, String, Array, Promise, JSON, URLSearchParams, setTimeout, window: { TM_LOCALE: 'de' }, location: { hostname: 'tm.test', port: '' },
    document: { activeElement: null, getElementById: id => (id === 'pqReady' ? box : null), querySelector: () => ({ content: 'tok' }) }, _agentList: [{ id: 'a1', name: '<b>edge</b>' }],
    t: (s, v) => fill(s, v, String), th: (s, v) => fill(s, v, esc), tc: (_c, s) => s, thc: (_c, s) => s, tn: (a, b, n, v) => fill(n === 1 ? a : b, v, String), thn: (a, b, n, v) => fill(n === 1 ? a : b, v, esc), tmHtml: html => ({ html }),
    localStorage: { setItem() {} }, _tmWayMinutes: () => 'about 3 minutes', _tmWayAgain: () => (lost ? new Promise(done => { comeBack = done; }) : Promise.resolve()),
    tmNumber: String, tmDate: String, pctText: () => '', _esc: esc, _tlsSrv: () => '', switchTab() {}, refreshTlsOptionsTab: async () => { redraws++; }, _errText: async r => r.text, _netErrText: (_e, s) => s, showToast() {},
    fetch: async (url, init) => { calls.push({ url, ...(init || {}) }); const next = answers.shift(); if (next === undefined) throw new Error('nobody'); if (next.fail) return { ok: false, text: next.fail }; return { ok: true, json: async () => next }; },
});
vm.runInContext(src.slice(src.indexOf('const _pqr = {')) + '\n_pqs.wait = 0; globalThis.pq = { _pqr, _pqs, _pqsHtml, _pqsSet, _pqsLook, _pqsSave, _pqsAfter, _pqsTest, _pqsAct, pqReadyReset };', c);
const { pq } = c;
const names = (...list) => ({ list, all: list.length });
const step = (more = {}) => ({ offer: true, reasons: [], changes: [{ file: 'tls.yml', lines: [{ kind: ' ', text: 'tls:' }, { kind: 'gap', text: '' }, { kind: '+', text: '  minVersion: VersionTLS13' }, { kind: '-', text: '  a: <img src=x>' }] }], seen: 'abc', unsure: false, ...more });
const nothing = { offer: false, reasons: [], changes: [], seen: 'x', unsure: false };
const own = (state, more = {}) => ({ state, hosts: ['tm.test'], routes: ['tm@file'], points: ['websecure'], label: '', why: '', ...more });
const plan = (more = {}) => ({ ok: true, state: 'off', undone: false, version: '3.8.3', names: ['X25519MLKEM768'], file: 'tls.yml', folder: '/app/config', files: ['tls.yml', 'b.yml'], made: false, yaml: 'tls: x', result: 'ready', classic: 0, period: {}, conflicts: [],
    covered: names('app@file'), apart: names(), passthrough: names(), link: null, errors: [], own: own('open'), also: [], here: true, signIn: '', kept: ['tm'], idle: 180, keep: nothing, on: step(), off: nothing, unkeep: nothing, ...more });
const good = [{ host: 'tm.test', entryPoint: 'websecure', result: 'ok', status: 401 }];
const html = (p, now = {}) => pq._pqsHtml('', { plan: p, choice: { file: '' }, ticks: {}, way: good, browser: { browser: 'pq' }, ...now });
const off = (text, what = 'on') => new RegExp(`data-pqs="${what}" aria-disabled="true"`).test(text);
const live = (text, what) => new RegExp(`data-pqs="${what}" aria-disabled="false"`).test(text);

const run = async () => {
    check(pq._pqsHtml('', {}).includes('data-pqs="look"') && !pq._pqsHtml('', {}).includes('data-pqs="on"'), 'nothing can be switched before looking', '');
    const ready = html(plan());
    check(live(ready, 'on') && !ready.includes('data-pqs-set='), 'an open and tested way and a ready check need no extra step', ready);
    check(ready.includes('<code dir="ltr">tls.yml</code>') && ready.includes('<code dir="ltr">/app/config</code>') && ready.includes('<code>minVersion</code>') && ready.includes('<code>curvePreferences</code>'), 'the way back names the folder, the file and the two lines', ready);
    check(ready.includes('pqs-add">+   minVersion') && ready.includes('&lt;img') && !ready.includes('<img') && ready.includes('dir="ltr"'), 'the change is shown as text', ready);
    check(ready.includes('Authentik') && !html(plan({ own: own('none') })).includes('Authentik'), 'an app in front of the sign-in is always mentioned', '');
    for (const [label, now] of [['not tested yet', { way: null }], ['421', { way: [{ host: 'tm.test', result: 'misdirected' }] }], ['one of two unknown', { way: [...good, { host: 'b.test', result: 'unknown' }] }], ['nothing tested', { way: [] }]]) {
        check(off(html(plan(), now)) && html(plan(), now).includes('data-pqs-set="lockout"') && live(html(plan(), { ...now, ticks: { lockout: true } }), 'on'), `${label}: the switch needs the confirmation`, html(plan(), now));
    }
    const certs = html(plan({ unkeep: step() }), { after: { what: 'keep', state: 'done' }, way: [{ host: 'tm.test', result: 'certificate' }] });
    check(certs.includes('asks for a client certificate') && !certs.includes('did not work here') && certs.includes('pqs-untested') && !certs.includes('pqs-good\" aria-hidden=\"true\"></i> <code>') && off(certs), 'a client certificate: not tested, but not failed either', certs);
    check(live(html(plan(), { way: [{ host: 'tm.test', result: 'front' }] }), 'on'), 'a sign-in page in front lets the device through', '');
    const first = html(plan({ own: own('keep'), keep: step(), kept: [] }));
    check(live(first, 'keep') && off(first) && first.includes('Skip step 1') && first.includes('may lose contact for about 3 minutes') && first.includes('Step 1') && first.includes('wildcard certificate'), 'step 1 comes first and says what happens', first);
    const direct = html(plan({ own: own('keep'), keep: step(), here: false }));
    check(!direct.includes('may lose contact') && !direct.includes('wildcard'), 'pages that are not affected are not warned', direct);
    for (const result of ['not_ready', 'cannot_tell', 'unused_routes']) check(off(html(plan({ result }))) && live(html(plan({ result }), { ticks: { accept: true } }), 'on'), `${result} needs the tick`, result);
    const blocked = html(plan({ own: own('blocked', { why: 'It is <i>docker</i>', label: 'traefik.x=1' }) }));
    check(off(blocked) && blocked.includes('traefik.x=1') && blocked.includes('&lt;i&gt;') && !blocked.includes('data-pqs="keep"'), 'a way that cannot be kept open', blocked);
    check(html(plan({ own: own('none') })).includes('no route to tm.test') && live(html(plan({ own: own('none') })), 'on'), 'no way through this Traefik', '');
    const also = html(plan({ also: [own('keep', { routes: ['two@file'] }), own('blocked', { routes: ['three@docker'], why: 'docker' })], keep: step() }));
    check(also.includes('two@file') && also.includes('three@docker') && live(also, 'keep'), 'other routes to Traefik Manager are named', also);
    const two = html(plan({ own: own('keep', { routes: ['a@file', 'b@file'] }), keep: step(), silent: Array.from({ length: 12 }, (_, i) => `<s${i}>.test`) }));
    check(first.includes('gets a TLS profile of its own') && two.includes('get a TLS profile of their own') && two.includes('did not answer in time') && two.includes('&lt;s9&gt;') && !two.includes('s10') && two.includes('(+2)'), 'several routes, and addresses that did not answer', two);
    const closed = [{ host: 'tm.test', result: 'misdirected' }], justKept = { after: { what: 'keep', state: 'done' }, way: closed };
    const failed = html(plan({ unkeep: step() }), justKept);
    check(live(failed, 'unkeep') && failed.includes('Take step 1 back') && failed.includes('Step 1 did not work here') && !failed.includes('stays open for every device'), 'step 1 failed: it can be taken back at once', failed);
    check(!html(plan({ unkeep: step() }), { way: closed }).includes('Take step 1 back') && !html(plan({ unkeep: step() }), { ...justKept, way: good }).includes('Take step 1 back') && !html(plan({ unkeep: step({ unsure: true }) }), justKept).includes('Take step 1 back'), 'and only then', '');
    const tick = 'stays open for every device', kept = { after: { what: 'keep', state: 'done' } };
    for (const [label, p, now, box, says] of [['no result', {}, { way: [] }, 'untested', 'There was no result'], ['no connection', {}, { way: [{ host: 'tm.test', result: 'unknown', status: 0 }] }, 'untested', 'got no connection'],
        ['another answer', {}, { way: [{ host: 'tm.test', result: 'unknown', status: 502 }] }, 'untested', 'HTTP 502'], ['421', {}, { way: closed }, 'closed', '421'],
        ['blocked', { own: own('blocked', { why: 'Another <b>profile</b>' }) }, { way: null }, 'closed', 'Another &lt;b&gt;profile']]) {
        const text = html(plan({ unkeep: step(), ...p }), { ...kept, ...now });
        check(!text.includes(tick) && !text.includes('pqs-done') && text.includes('pqs-after pqs-' + box) && text.includes(says) && live(text, 'unkeep') && text.includes('Take step 1 back') && live(text, 'test'), `${label}: no green, the reason and both buttons`, text);
    }
    const running = html(plan(), { ...kept, way: null, testing: true }), passed = html(plan({ unkeep: step() }), kept);
    check(!running.includes(tick) && running.includes('pqs-testing') && passed.includes(tick) && passed.includes('pqs-done') && !passed.includes('Take step 1 back'), 'green only after the test passed', running);
    check(!html(plan({ own: own('blocked', { why: 'x' }), unkeep: step() })).includes('Take step 1 back'), 'a way that was blocked before is no failed step 1', '');
    const no = html(plan({ on: { ...nothing, reasons: [{ code: 'two_files', text: 'In two <files>' }] } }));
    check(!no.includes('data-pqs="on"') && no.includes('In two &lt;files&gt;') && no.includes('data-pqs="copy"') && no.includes('two of them can stop every route'), 'not offered: the reason and the YAML', no);
    check(html(plan({ made: true })).includes('data-pqs-set="file"') && !ready.includes('data-pqs-set="file"'), 'the file can be chosen for a new profile only', '');
    const on = html(plan({ state: 'on', off: step() }));
    check(live(on, 'off') && on.includes('Allow all devices again') && !on.includes('data-pqs="on"'), 'on offers the way back', on);
    for (const state of ['changed', 'by_hand']) check(off(html(plan({ state, off: step() })), 'off') && live(html(plan({ state, off: step() }), { ticks: { force: true } }), 'off'), `${state} asks first`, state);
    const undone = html(plan({ undone: true, off: { ...nothing, offer: true } }));
    check(undone.includes('by hand') && live(undone, 'off') && undone.includes('Remove the note'), 'taken back by hand is said', undone);
    const clean = html(plan({ unkeep: step() })), unsure = html(plan({ unkeep: step({ unsure: true }) }));
    check(live(clean, 'unkeep') && off(unsure, 'unkeep') && off(html(plan({ state: 'on', off: step(), unkeep: step() })), 'unkeep') === false, 'cleaning up is a step of its own', clean);
    const old = { browser: { browser: 'classic', reason: '' } };
    check(html(plan({ own: own('blocked', { why: 'x' }) }), old).includes('no longer reaches Traefik Manager'), 'an old browser is told before', '');
    const late = html(plan({ state: 'on', off: step(), own: own('blocked', { why: 'x' }) }), old);
    check(late.includes('It works only until you close it') && live(late, 'off'), 'and after, with the way back next to it', late);
    check(html(plan({ state: 'on', off: step(), own: own('blocked', { why: 'x' }) }), { browser: { browser: 'unknown', reason: 'proxy' } }).includes('Cloudflare'), 'what cannot be known is said', '');
    check(html(plan({ link: { host: 'edge.test', pq: 'refused' } })).includes('may lose this agent') && html(plan({ link: { host: 'edge.test', pq: 'accepted' } })).includes('1.17'), 'the address of the agent', '');
    check(html(plan({ signIn: 'id.test' })).includes('sign in through id.test') && !ready.includes('sign in through id'), 'a sign-in behind the same Traefik', '');
    check(pq._pqsHtml('a1', { plan: plan(), choice: {}, ticks: {} }).includes('&lt;b&gt;edge&lt;/b&gt;'), 'names of servers are text', '');
    const gone = html(plan(), { after: { state: 'lost', what: 'on', file: 'tls.yml', folder: '/app/config', errors: [] } });
    check(!gone.includes('data-pqs=') && gone.includes('minVersion') && gone.includes('/app/config'), 'a lost page shows only the way back', gone);

    const seen = (more = {}) => ({ ok: true, after: { known: true, errors: [], classic: 'unknown', pq: 'unknown', ...more } });
    const after = async (what, list, p = plan()) => { answers = list; return (await pq._pqsAfter('', what, p, pq._pqr.seq)).state; };
    const six = x => Array(6).fill(x);
    for (const [label, what, list, want] of [['classic refused', 'on', [seen({ classic: 'refused', pq: 'accepted' })], 'taken'], ['late', 'on', [seen({ classic: 'accepted' }), seen({ classic: 'refused' })], 'taken'], ['still classic', 'on', six(seen({ classic: 'accepted', pq: 'accepted' })), 'not_taken'],
        ['nobody is served', 'on', six(seen({ classic: 'refused', pq: 'refused' })), 'broken'], ['a route with an error', 'on', six(seen({ classic: 'refused', errors: [{ router: 'x', error: 'bad' }] })), 'broken'], ['nothing to test', 'on', six(seen()), 'unknown'],
        ['Traefik is silent', 'on', six(seen({ known: false })), 'unknown'], ['the page is out', 'on', [], 'lost'], ['back', 'off', [seen({ classic: 'accepted' })], 'taken'], ['back, still refused', 'off', six(seen({ classic: 'refused' })), 'not_taken']]) check(await after(what, list) === want, label, want);
    check(await after('on', six(seen({ classic: 'refused', errors: [{ router: 'x', error: 'old' }] })), plan({ errors: [{ router: 'x', error: 'old' }] })) === 'taken', 'an error from before is not blamed on the change', '');

    pq._pqr.servers.set('', { data: {} });
    pq._pqs.set('', {});
    calls.length = 0;
    const mark = 'a'.repeat(32);
    answers = [plan({ result: 'not_ready' }), { way: good }, { ok: true, mark }, { ok: true }, { ok: true, browser: 'classic', reason: '' }];
    await pq._pqsLook('', {});
    check(calls[0].url.includes('hostname=tm.test') && calls[0].url.includes('port=') && calls[1].url.includes('test=1') && calls[2].url.includes('mark=new') && calls[3].url.endsWith('mark=' + mark) && calls[4].url.includes('curve=' + mark) && pq._pqs.get('').browser.browser === 'classic', 'looking tests the way and this browser', calls);
    await pq._pqsSave('', 'on');
    check(calls.length === 5, 'without the tick nothing is sent', calls.length);
    pq._pqsSet('', 'accept', true);
    answers = [{ ok: true }, seen({ classic: 'refused' }), plan({ state: 'on', off: step(), here: false }), { way: good }];
    await pq._pqsSave('', 'on');
    const sent = JSON.parse(calls[5].body);
    check(sent.do === 'on' && sent.seen === 'abc' && sent.accept === 'not_ready' && sent.server === '' && calls[5].headers['X-CSRF-Token'] === 'tok' && redraws === 1, 'one server, with what was seen', sent);
    check(pq._pqs.get('').plan.state === 'on' && pq._pqs.get('').after.state === 'taken', 'and says how it went', pq._pqs.get(''));
    answers = [{ ok: true }];
    pq._pqs.set('', { plan: plan({ own: own('keep'), keep: step() }), choice: {}, ticks: {} });
    calls.length = 0;
    lost = true;
    const saving = pq._pqsSave('', 'keep');
    await new Promise(r => setTimeout(r, 30));
    check(JSON.parse(calls[0].body).do === 'keep' && calls.length === 2 && calls[1].url === '/api/way/' + '0'.repeat(32) && pq._pqs.get('').after.state === 'waiting', 'step 1 asks once and waits for the page to come back', calls.length);
    answers = [plan({ here: false }), { way: closed }, { way: closed }, { way: good }];
    lost = false;
    comeBack();
    await saving;
    check(pq._pqs.get('').after.state === 'done' && pq._pqs.get('').way[0].result === 'ok', 'then it tests the way, up to three times while Traefik still reloads', pq._pqs.get(''));
    answers = [{ way: [] }, { way: [] }, { way: [] }, plan({ here: false, own: own('blocked', { why: 'by hand' }), unkeep: step() })];
    pq._pqs.set('', { plan: plan({ here: false }), choice: {}, ticks: {}, after: { what: 'keep', state: 'done' } });
    calls.length = 0;
    await pq._pqsTest('');
    check(calls.length === 4 && !calls[3].url.includes('test=1') && pq._pqs.get('').plan.own.state === 'blocked' && node('[data-pqs-body]', '').innerHTML.includes('by hand') && node('[data-pqs-body]', '').innerHTML.includes('Take step 1 back'), 'a route that appears during the test: the page looks again and names it', calls);
    answers = [{ way: [] }, plan({ here: false, own: own('blocked', { why: 'by hand' }), unkeep: step() })];
    pq._pqs.set('', { plan: plan({ here: false }), choice: {}, ticks: {}, after: { what: 'keep', state: 'done' } });
    calls.length = 0;
    lost = true;
    const meanwhile = pq._pqsTest('');
    await new Promise(r => setTimeout(r, 30));
    check(calls.length === 0, 'while contact is lost the test waits', calls.length);
    answers.unshift({ way: [] }, { way: [] });
    lost = false;
    comeBack();
    await meanwhile;
    check(!pq._pqs.get('').testing && pq._pqs.get('').plan.own.state === 'blocked' && !node('[data-pqs-body]', '').innerHTML.includes('animate-spin'), 'and ends with an answer', pq._pqs.get(''));
    answers = [{ way: [] }];
    pq._pqs.set('', { plan: plan({ here: false }), choice: {}, ticks: {} });
    await pq._pqsTest('');
    check(!pq._pqs.get('').testing && pq._pqs.get('').error && !node('[data-pqs-body]', '').innerHTML.includes('animate-spin'), 'a look that fails ends the test too', pq._pqs.get(''));
    answers = [plan({ here: false }), { way: [] }, plan({ here: false }), { way: [] }];
    pq._pqs.set('', { plan: plan({ here: false }), choice: {}, ticks: {} });
    calls.length = 0;
    pq._pqsAct('', 'test');
    await new Promise(r => setTimeout(r, 60));
    check(calls.length === 4 && !answers.length && !pq._pqs.get('').testing && !node('[data-pqs-body]', '').innerHTML.includes('stays open for every device'), 'Test again looks at the routes too, and stops when there is no result', calls);
    answers = [{ fail: 'No <way>' }];
    pq._pqs.set('', { plan: plan(), choice: {}, ticks: {}, way: good });
    await pq._pqsSave('', 'on');
    check(node('[data-pqs-body]', '').innerHTML.includes('No &lt;way&gt;') && node('[data-pqs-body]', '').innerHTML.includes('Look again'), 'a refusal is shown with a way on', node('[data-pqs-body]', '').innerHTML);
    let give;
    c.fetch = () => new Promise(r => { give = r; });
    pq._pqs.set('a1', {});
    const slow = pq._pqsLook('a1', {});
    pq.pqReadyReset();
    give({ ok: true, json: async () => plan() });
    await slow;
    check(pq._pqs.size === 0, 'a server switch clears it, a late answer is dropped', pq._pqs.size);
    if (fails) process.exit(1);
    console.log('post-quantum only switch: all checks passed');
};
run();
