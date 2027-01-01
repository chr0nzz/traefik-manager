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
const shape = () => { const set = new Set(); return { add: x => set.add(x), remove: x => set.delete(x), contains: x => set.has(x), toggle: (x, on) => (on ? set.add(x) : set.delete(x)) }; };
const nodes = new Map(), heard = {};
const node = id => { if (!nodes.has(id)) nodes.set(id, { id, innerHTML: '', textContent: '', dataset: {}, classList: shape(), focus() { c.document.activeElement = this; }, contains: () => false, querySelector: () => null, querySelectorAll: () => [], setAttribute(k, v) { this[k] = v; } }); return nodes.get(id); };
const calls = [], timers = new Map();
let wide = false, dock = false, tabNow = 'tls', toasts = [], answers = [], redraws = 0, lost = false, comeBack = () => {}, server = '', clock = 1e6, tick = 0;
const c = vm.createContext({
    Map, Set, Number, String, Array, Object, Math, Promise, JSON, URLSearchParams, setTimeout, Date: { now: () => clock }, setInterval: fn => { timers.set(++tick, fn); return tick; }, clearInterval: id => timers.delete(id),
    window: { TM_LOCALE: 'de' }, location: { hostname: 'tm.test', port: '' },
    document: { activeElement: null, getElementById: id => (['pqTick', 'pqTitle', 'pqLeft', 'pqSaid', 'pqChecks', 'pqCardLeft'].includes(id) && !panel().includes(`id="${id}"`) ? null : node(id)), querySelector: q => (q === '#pqPanel .pqw-body' ? { set innerHTML(x) { node('pqPanel').innerHTML = x; } } : null), querySelectorAll: () => [], addEventListener: (k, fn) => { (heard[k] ||= []).push(fn); } },
    _agentList: [{ id: 'a1', name: '<b>edge</b>' }], _tlsSrv: () => server, switchTab() {}, closeOtherPanels: () => {}, _initDetailPanelSizers() {}, _detailDockActive: () => wide, setDetailDockOpen: on => { dock = on; }, get _activeTab() { return tabNow; }, _csrfHeaders: () => ({ 'X-CSRF-Token': 'tok' }),
    t: (s, v) => fill(s, v, String), th: (s, v) => fill(s, v, esc), tc: (_c, s) => s, thc: (_c, s) => s, tn: (a, b, n, v) => fill(n === 1 ? a : b, v, String), thn: (a, b, n, v) => fill(n === 1 ? a : b, v, esc), tmHtml: html => ({ html }),
    localStorage: { setItem() {} }, _tmWayMinutes: () => 'about 3 minutes', _tmWayAgain: () => (lost ? new Promise(done => { comeBack = done; }) : Promise.resolve()),
    tmNumber: String, tmDate: String, pctText: (a, b) => Math.round(100 * a / b) + '%', _esc: esc, refreshTlsOptionsTab: async () => { redraws++; }, _errText: async r => r.text, _netErrText: (_e, s) => s, showToast: x => toasts.push(x),
    fetch: async (url, init) => { calls.push({ url, ...(init || {}), sent: init && init.body ? JSON.parse(init.body) : null }); const next = answers.shift(); if (next === undefined) throw new Error('nobody'); return { ok: !next.code, json: async () => next }; },
});
const panel = () => nodes.get('pqPanel')?.innerHTML || '';
const from = src.indexOf('const _pq = {');
vm.runInContext(src.slice(from) + '\n_pq.wait = 0; globalThis.x = { _pq, _pqActs, _pqCardHtml, pqReadyReset, pqReadyOpen, pqClose, _pqLoad, _pqAnswer, pqAside };', c);
const { x } = c, act = what => x._pqActs[what]();
const row = (name, more = {}) => ({ id: name + '@file', name, hosts: [name + '.test'], state: 'default', can: true, keep: false, listed: false, signIn: false, why: '', label: '', profile: 'default', seen: [], ...more });
const card = (more = {}) => ({ ok: true, state: 'off', left: 0, more: false, wait: false, went: '', late: false, strict: 3, open: 0, rows: [row('zebra', { keep: true, listed: true, seen: [{ device: 'TV <x>', home: true, ago: 0 }] }), row('yak'), row('ox', { can: false, why: 'From <i>Docker</i>', label: 'traefik.x=1', listed: true, signIn: true })],
    tm: { state: 'keep', hosts: ['tm.test'], routes: ['tm@file'], why: '', label: '', strict: false, can: true }, here: true, prove: false, offer: true, reasons: [], link: '', errors: [], counted: { known: true, filling: false, reason: '', requests: 1000, classic: 10, days: 14, bots: 7, names: true }, idle: 180, profiles: false, ...more });
const look = (more = {}) => ({ ok: true, strict: 2, open: ['zebra@file'], next: true, on: false, tick: false, seen: 'abc', file: 'a.yml', folder: '/conf', changes: [{ file: 'a.yml', lines: [{ kind: '+', text: '<img src=x>' }, { kind: 'gap', text: '' }] }], idle: 180, here: true, opens: [], closes: [], ...more });
const shown = more => { x._pq.card = card(more); x._pq.error = ''; x._pq.said = null; return x._pqCardHtml(); };
const settle = async () => { for (let i = 0; i < 90; i++) await new Promise(r => setTimeout(r, 1)); };

const run = async () => {
    const off = shown();
    check(off.includes('data-pq="start"') && off.includes('Set up') && off.includes('99%') && !off.includes('data-pq="off"') && !off.includes('Not ready'), 'off', off);
    const on = shown({ state: 'on', open: 4, tm: { state: 'open', hosts: [], routes: [], why: '', label: '' } });
    check(on.includes('3 sites refuse older devices') && on.includes('4 sites and Traefik Manager stay open') && on.includes('Change') && on.includes('Turn off') && !on.includes('Not ready'), 'on', on);
    check(on.includes('certificate or connection error') && !off.includes('certificate or connection error'), 'on: what a refused app looks like', on);
    const waits = shown({ state: 'on', left: 40 });
    check(waits.includes('data-pq="answer"') && !waits.includes('data-pq="start"'), 'an open question comes first', waits);
    const half = shown({ wait: true });
    check(half.includes('Go on') && half.includes('data-pq="drop"') && half.includes('nothing is strict yet'), 'left in the middle', half);
    const no = shown({ offer: false, reasons: [{ code: 'x', text: 'Because <b>' }] });
    check(!no.includes('data-pq="start"') && no.includes('Because &lt;b&gt;'), 'not possible: the reason', no);
    check(shown({ went: 'auto' }).includes('went back by itself') && shown({ state: 'on', went: 'changed' }).includes('somebody changed') && shown({ state: 'on', left: 1, late: true }).includes('tries again'), 'how the last change ended', '');

    x._pq.card = card();
    act('start');
    const one = panel();
    check(one.includes('>zebra<') && one.includes('TV &lt;x&gt; at home, today') && !one.includes('>yak</b>') && one.includes('<option value="yak@file">') && one.includes('Your sign-in page') && one.includes('From &lt;i&gt;Docker') && one.includes('traefik.x=1') && one.includes('Stays open, so you can get back in') && one.includes('7 requests from bots') && !one.includes('<i>Docker'), 'step 1', one);
    check((one.match(/role="switch"/g) || []).length === 2 && one.includes('aria-checked="true"') && !one.includes('User-Agent'), 'only what can be switched has a switch', one);
    x._pq.card = card({ rows: [row('left'), row('right')], counted: { known: false, filling: false, reason: 'No JSON <x>', requests: 0, classic: 0, days: 14, bots: 0, names: false } });
    act('start');
    check(panel().includes('not known which sites') && panel().includes('No JSON &lt;x&gt;') && !panel().includes('data-pq-row="0"') && panel().includes('<option value="left@file">') && !panel().includes('sign-in page'), 'nothing counted, no sign-in page: sites are added by hand', panel());
    x._pq.card = card({ counted: { ...card().counted, names: false } });
    act('start');
    check(panel().includes('User-Agent: keep') && !panel().includes('defaultMode'), 'the narrow setting for device names', panel());

    x._pq.card = card();
    act('start');
    heard.change.forEach(f => f({ target: { id: 'pqMore', value: 'yak@file' } }));
    check(panel().includes('Added by you') && (panel().match(/aria-checked="true"/g) || []).length === 3, 'a site added by hand', panel());
    const button = { dataset: { pqRow: '0' }, classList: shape(), setAttribute(k, v) { this[k] = v; } };
    heard.click.forEach(f => f({ target: { closest: q => (q === '[data-pq-row]' ? button : null) } }));
    check(button['aria-checked'] === 'false' && node('pqState0').textContent === 'Strict', 'a switch says what it does', button);

    act('start');
    calls.length = 0;
    answers = [look()];
    await act('two');
    check(calls[0].sent.do === 'look' && calls[0].sent.open.join() === 'zebra@file' && calls[0].headers['X-CSRF-Token'] === 'tok' && panel().includes('Ready to switch on?') && panel().includes('Traefik Manager, zebra') && panel().includes('about 3 minutes') && panel().includes('&lt;img src=x&gt;') && panel().includes('<code dir="ltr">/conf</code>') && panel().includes('curvePreferences') && !panel().includes('pqTick'), 'step 2', panel());
    answers = [{ ok: true, next: true }, {}, { ok: true }, card({ state: 'on', left: 60, tm: { state: 'open', hosts: [], routes: [], why: '', label: '' } }), { ok: true, mark: 'a'.repeat(32) }, { ok: true, after: { errors: [{ router: 'new@file', error: 'bad' }] } }, { ok: true }, { ok: true, browser: 'pq' }];
    lost = true;
    calls.length = 0;
    const going = act('run');
    await settle();
    check(calls.length === 2 && calls[0].sent.do === 'prepare' && calls[0].sent.seen === 'abc' && calls[1].url === '/api/way/' + '0'.repeat(32) && panel().includes('back in contact'), 'nothing becomes strict while this page has no contact', calls.map(y => y.url));
    x.pqClose();
    check(node('pqPanel').classList.contains('open'), 'it cannot be closed by accident while it works', '');
    lost = false;
    comeBack();
    await going;
    await settle();
    check(calls[2].sent.do === 'on' && !calls[2].sent.anyway && panel().includes('Does everything work?') && node('pqLeft').textContent === '60' && node('pqChecks').innerHTML.includes('This browser can do') && node('pqChecks').innerHTML.includes('new@file'), 'then it switches and asks', [calls.length, node('pqChecks').innerHTML]);
    x.pqClose();
    check(node('pqPanel').classList.contains('open') && !panel().includes('data-pq="close"'), 'the question stays', '');
    clock += 10000;
    timers.forEach(f => f());
    check(node('pqLeft').textContent === '50', 'the clock runs with the server', node('pqLeft').textContent);
    answers = [{ ok: true }, card({ state: 'on' })];
    calls.length = 0;
    await act('keep');
    check(calls[0].sent.do === 'confirm' && x._pq.said.text.startsWith('Saved') && !node('pqPanel').classList.contains('open') && redraws === 1, 'keep it', x._pq.said);

    answers = [card({ state: 'on', left: 2, more: true })];
    await x._pqLoad();
    answers = [{ ok: true, mark: 'x' }, { ok: true, after: { errors: [] } }];
    x._pqAnswer();
    await settle();
    check(!panel().includes('data-pq="more"'), 'more time only once', '');
    clock += 3000;
    answers = [...Array(30).fill({ code: 'gone', ok: false }), card({ state: 'on', left: 1 }), card({ went: 'auto' })];
    timers.forEach(f => f());
    await settle();
    check(x._pq.said.text.includes('went back by itself') && !node('pqPanel').classList.contains('open'), 'nobody answered', x._pq.said);

    answers = [card({ state: 'on', left: 30, prove: true, tm: { state: 'blocked', hosts: [], routes: [], why: 'w', label: '' } })];
    await x._pqLoad();
    answers = [{ ok: true, mark: 'b'.repeat(32) }, { ok: true, after: { errors: [] } }, { ok: true }, { ok: true, browser: 'classic' }];
    x._pqAnswer();
    await settle();
    check(node('pqChecks').innerHTML.includes('cannot do post-quantum'), 'an old browser is told', node('pqChecks').innerHTML);
    calls.length = 0;
    answers = [{ ok: true, mark: 'c'.repeat(32) }, { ok: true }, { ok: true, browser: 'classic' }, { code: 'not_proven', ok: false, message: 'Confirm <elsewhere>' }];
    await act('keep');
    check(calls.at(-1).sent.mark === 'c'.repeat(32) && node('pqSaid').textContent === 'Confirm <elsewhere>' && node('pqPanel').classList.contains('open'), 'and cannot confirm', calls.at(-1));
    answers = [{ ok: true }];
    await act('back');
    check(x._pq.said.text.startsWith('Went back'), 'go back', x._pq.said);

    x._pq.card = card();
    act('start');
    answers = [look({ tick: true })];
    await act('two');
    calls.length = 0;
    await act('run');
    check(calls.length === 0 && panel().includes('id="pqTick"'), 'without the tick nothing is sent', calls);
    answers = [look()];
    await act('two');
    answers = [{ ok: true, next: true }, {}, { code: 'test_failed', ok: false, failed: [{ name: 'zebra', host: 'z.test', text: 'Refused <421>' }] }];
    await act('run');
    check(panel().includes('Nothing is strict yet') && panel().includes('Refused &lt;421&gt;') && panel().includes('data-pq="anyway"') && panel().includes('data-pq="one"'), 'a site that fails is named before', panel());
    answers = [{ code: 'changed_since', ok: false, message: 'Changed' }];
    calls.length = 0;
    await act('anyway');
    check(calls[0].sent.anyway === true && calls[0].sent.do === 'on' && panel().includes('Changed') && panel().includes('Look again'), 'go on anyway, and a refusal', panel());
    x.pqClose();
    x._pq.card = card({ state: 'by_hand' });
    act('off');
    check(panel().includes('not as Traefik Manager wrote it'), 'a profile made by hand is changed only after a word', panel());
    answers = [{ ok: true }];
    calls.length = 0;
    await act('offnow');
    check(calls[0].sent.do === 'off' && calls[0].sent.force === true, 'turn off', calls[0]);

    x._pq.card = card({ state: 'on', rows: [row('door', { listed: true, signIn: true, seen: [{ device: 'Chrome', home: false, ago: 1 }] })] });
    act('start');
    check(panel().includes('id="pqState0">Strict<') && panel().includes('Chrome on the internet, 1 day ago') && panel().includes('refused now'), 'on: a device is a hint, the switch shows what is in place', panel());
    answers = [look({ on: true, next: false, open: [], changes: [] })];
    await act('two');
    check(panel().includes('Nothing changes') && !panel().includes('data-pq="run"'), 'nothing to change: nothing to save', panel());
    act('start');
    const lock = { dataset: { pqRow: 'tm' }, classList: shape(), setAttribute(k, v) { this[k] = v; } };
    heard.click.forEach(f => f({ target: { closest: q => (q === '[data-pq-row]' ? lock : null) } }));
    check(lock['aria-checked'] === 'false' && node('pqTm').innerHTML.includes('file on the server') && node('pqStatetm').textContent === 'Strict', 'Traefik Manager strict: one clear warning', node('pqTm').innerHTML);
    answers = [look({ on: true, opens: ['<b>'], closes: ['Traefik Manager'], reopens: true })];
    calls.length = 0;
    await act('two');
    check(calls[0].sent.tmStrict === true && panel().includes('Opens:</b> &lt;b&gt;') && panel().includes('Becomes strict:</b> Traefik Manager') && panel().includes('all sites are open') && panel().includes('confirm it with a browser'), 'step 2 names what changes', panel());
    calls.length = 0;
    answers = [{ ok: true, next: true }, {}, { ok: true, mark: 'e'.repeat(32) }, { ok: true }, { ok: true, browser: 'pq' }, { ok: false, code: 'not_proven', message: 'no' }];
    await act('run');
    const closing = calls.find(y => y.sent?.do === 'on')?.sent;
    check(closing?.tmStrict === true && closing.mark === 'e'.repeat(32), 'the browser shows what it can before TM becomes strict', closing);
    x.pqClose();
    check(shown({ state: 'on', tm: { state: 'keep', strict: true, can: true } }).includes('Traefik Manager refuses older devices too') && shown({ wait: true, reopened: true }).includes('data-pq="back"'), 'the card says it', '');
    x._pq.card = card({ tm: { state: 'keep', strict: false, can: false, no: 'Because <i>' } });
    act('start');
    check(!panel().includes('data-pq-row="tm"') && panel().includes('Because &lt;i&gt;'), 'not offered: the reason', panel());
    x.pqClose();

    wide = true;
    x._pq.card = card();
    act('start');
    check(dock === true && node('pqPanel').classList.contains('open'), 'in fluid width the page slides over', dock);
    x.pqAside();
    check(dock === false && !x._pq.step && !node('pqPanel').classList.contains('open'), 'another panel closes the first step', x._pq.step);
    act('start');
    answers = [look()];
    await act('two');
    toasts.length = calls.length = 0;
    answers = [{ ok: true, next: true }, {}, { ok: true }, card({ state: 'on', left: 60 }), { ok: true, mark: 'd'.repeat(32) }, { ok: true, after: { errors: [] } }, { ok: true }, { ok: true, browser: 'pq' }];
    lost = true;
    const aside = act('run');
    await settle();
    x.pqAside();
    check(dock === false && !node('pqPanel').classList.contains('open') && x._pq.step === 'run' && node('pqCard').innerHTML.includes('Working on it') && node('pqCard').innerHTML.includes('data-pq="show"'), 'it works on behind another panel, the card says so', node('pqCard').innerHTML);
    lost = false;
    comeBack();
    await aside;
    await settle();
    check(!node('pqPanel').classList.contains('open') && toasts.join() === 'It is on. Does everything work?' && node('pqCard').innerHTML.includes('pqCardLeft') && node('pqCard').innerHTML.includes('data-pq="answer"'), 'the question does not cover the other panel, a message and the card tell', [toasts, node('pqCard').innerHTML]);
    clock += 10000;
    timers.forEach(f => f());
    check(node('pqLeft').textContent === '50', 'the countdown goes on', node('pqLeft').textContent);
    const way = { dataset: { pq: 'answer' }, disabled: false, closest: () => true };
    heard.click.forEach(f => f({ target: { closest: q => (q === '[data-pq]' ? way : null) } }));
    check(dock === true && node('pqPanel').classList.contains('open') && panel().includes('data-pq="keep"') && x._pq.step === 'answer', 'the card leads back to the question', x._pq.step);
    answers = [{ ok: true }, card({ state: 'on' })];
    await act('keep');
    check(dock === false && !node('pqPanel').classList.contains('open'), 'afterwards the page has its full width', dock);

    act('start');
    answers = [look()];
    await act('two');
    answers = [{ ok: true, next: true }, {}];
    lost = true;
    calls.length = 0;
    const left = act('run');
    await settle();
    server = 'a1';
    x.pqReadyReset();
    lost = false;
    comeBack();
    await left;
    await settle();
    check(calls.length === 2 && calls[0].sent.server === '' && dock === false && !x._pq.step, 'another server is chosen meanwhile: nothing is sent to it', calls);
    wide = false;

    server = 'a1';
    answers = [];
    const late = x._pqLoad();
    x.pqReadyReset();
    await late;
    check(x._pq.card === null && x._pq.error === '', 'a server switch drops a late answer', x._pq);
    x._pq.card = card();
    act('start');
    check(panel().includes('&lt;b&gt;edge&lt;/b&gt;'), 'names of servers are text', panel());
    if (fails) process.exit(1);
    console.log('post-quantum only switch: all checks passed');
};
run();
