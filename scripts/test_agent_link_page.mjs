import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const read = f => readFileSync(join(root, 'static', 'js', f), 'utf8');
const piece = (s, from, to) => s.slice(s.indexOf(from), s.indexOf(to, s.indexOf(from)));
let fails = 0;
const check = (ok, label, got) => { if (!ok) { fails++; console.error('FAIL', label, JSON.stringify(got)?.slice(0, 700)); } };
const esc = s => String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
let active = null, due = null, shown = true, clock = 1e6;
const asks = [], classes = new Set();
const button = { dataset: {}, focus() { active = button; } };
const box = { isConnected: true, getClientRects: () => (shown ? [1] : []), contains: e => e === button, set innerHTML(v) { this.text = v; active = null; }, get innerHTML() { return this.text || ''; }, querySelector: () => { const m = box.innerHTML.match(/data-agent-link="(\w+)"/); button.dataset.agentLink = m?.[1]; return m ? button : null; } };
let bar = null, sent = [], tabs = 0, now = 'a1', ok = true;
const main = { insertAdjacentHTML: (_w, html) => { bar = { html, dataset: {}, button: {}, querySelector: () => bar.button, remove() { bar = null; } }; } };
let yes = true, warned = 0;
const asked = [], loaded = [];
const c = vm.createContext({
    _agentSubLine: () => 'offline', _warnIfAgentUnreachable: () => { warned++; }, tc: (_c, x) => x, window: {},
    decodeURIComponent, encodeURIComponent, JSON, String, Date: { now: () => clock }, setTimeout: f => { due = f; return 1; }, clearTimeout: () => { due = null; },
    _agentHealthInfo: {}, _agentHealthCache: {}, _renderDrawerServerList() {},
    document: { documentElement: { classList: { toggle: (n, on) => (on ? classes.add(n) : classes.delete(n)) } }, get activeElement() { return active; }, getElementById: id => (id === 'agentLinkBar' ? bar : id === 'agent-link-a1' ? box : null), querySelector: () => main },
    _serverNow: () => now, _tmAppPath: x => x, _csrfHeaders: () => ({}), _agentRegistry: { a1: {} }, switchTab: x => { tabs++; loaded.push('tab ' + x); }, _activeTab: 'services', _staticPendingChanges: 0, _staticLoadedFor: 'a1', refreshRoutes: () => loaded.push('routes'), loadOverviewStats: () => loaded.push('cards'), refreshStaticTabAvailability: () => loaded.push('static'), showToast() {}, pingAgent() {}, _confirmWith: async o => { asked.push(o); active = null; return { ok: yes }; },
    t: s => s, th: esc, _esc: esc, _errText: async () => 'no', _netErrText: (_e, s) => s,
    fetch: async (url, init) => { if (!init) { asks.push(url); return { ok }; } sent.push([url, JSON.parse(init.body).pq_link]); return { ok }; },
});
vm.runInContext(piece(read('core.js'), 'const _agentLink = {}', 'function _serverOffline('), c);
vm.runInContext(piece(read('settings-modal.js'), 'function _agentLinkDraw(', 'async function pingAgent('), c);
const draw = (a, d) => { c._agentLinkDraw({ id: 'a1', url: 'https://x', ...a }, d); return box.innerHTML; };
const answer = (status, body) => ({ status, ok: status < 400, clone: () => ({ json: async () => body }) });
const settle = () => new Promise(r => setTimeout(r, 2));

const run = async () => {
    check(draw({ url: 'http://x' }, { ok: true }).includes('Not TLS') && !box.innerHTML.includes('data-agent-link') && box.innerHTML.includes('VPN'), 'http', box.innerHTML);
    check(draw({ pq_link: 'require' }, { link: 'pq', curve: '<X>' }).includes('pq-seen-pq') && box.innerHTML.includes('&lt;X&gt;') && box.innerHTML.includes('aria-checked="true"'), 'post-quantum only', box.innerHTML);
    check(draw({ pq_link: 'allow' }, { link: 'pq' }).includes('aria-checked="false"') && box.innerHTML.includes('data-agent-link="require"'), 'also older', box.innerHTML);
    check(draw({ pq_link: 'allow' }, { link: 'classic' }).includes('pq-seen-classic') && !box.innerHTML.includes('data-agent-link'), 'what it cannot do is not offered', box.innerHTML);
    check(draw({ pq_link: 'require' }, { link: 'classic' }).includes('no longer offers') && box.innerHTML.includes('data-agent-link="allow"') && !box.innerHTML.includes('role="switch"'), 'refused: a button', box.innerHTML);
    check(draw({ pq_link: 'require' }, { ok: false }).includes('Connection not known') && box.innerHTML.includes('data-agent-link="allow"'), 'down: the setting can still be changed', box.innerHTML);
    draw({ pq_link: 'require' }, { link: 'classic' });
    yes = false;
    const before = sent.length;
    await button.onclick();
    check(sent.length === before && asked.length === 1 && asked[0].message.includes('recorded now and broken later') && asked[0].okLabel === 'Also accept older encryption', 'asked first, and Cancel changes nothing', [sent, asked]);
    yes = true;
    await button.onclick();
    check(sent.at(-1).join() === '/api/agents/a1,allow' && box.innerHTML.includes('does not offer post-quantum') && !box.innerHTML.includes('data-agent-link'), 'the button', sent);

    c._agentLinkSeen('/api/agents/proxy/a1/configs', answer(502, { reason: 'not_post_quantum' }));
    await settle();
    check(bar && bar.html.includes('does not send its key') && bar.dataset.server === 'a1', 'the page says so', bar);
    yes = false;
    await bar.button.onclick();
    check(bar !== null && tabs === 0 && asked.length === 3, 'the bar asks too', [bar, tabs, asked.length]);
    yes = true;
    await bar.button.onclick();
    check(bar === null && tabs === 1 && sent.at(-1)[1] === 'allow', 'accepted there, the page loads again', [bar, tabs]);
    c._agentLinkSeen('/api/agents/a1/health', answer(200, { ok: false, reason: 'not_post_quantum' }));
    await settle();
    check(bar !== null, 'from the health check', bar);
    c._agentLinkSeen('/api/agents/a1/health', answer(200, { ok: true }));
    await settle();
    check(bar === null, 'and gone when it is back', bar);
    check(c._agentHealthInfo.a1.ok === true && c._agentHealthCache.a1 === 'var(--green)' && !classes.size, 'the server list and the page follow', [c._agentHealthInfo, [...classes]]);

    const seen = async (url, res) => { clock += 20000; asks.length = 0; c._agentLinkSeen(url, res); await settle(); return asks.join(); };
    const question = '/api/agents/a1/health';
    check(await seen('/api/routes/health?agent_id=a1', answer(200, { link: 'refused', routes: {} })) === question, 'the check that runs anyway knows it: look once', asks);
    check(await seen('/api/routes/health?agent_id=a1', answer(200, { routes: {} })) === '', 'nothing new, no question', asks);
    await seen(question, answer(200, { ok: false, reason: 'not_post_quantum' }));
    check(c.window._agentSubLine({ id: 'a1' }) === 'Refused' && c.window._agentSubLine({ id: 'a9' }) === 'offline', 'refused is not offline', 0);
    c.window._warnIfAgentUnreachable({ id: 'a1' });
    check(warned === 0, 'no second message about it', warned);
    check(bar !== null && classes.has('tm-agent-refused') && c._serverRefused(), 'everything else on the page is quiet', [...classes]);
    check(await seen('/api/routes/health?agent_id=a1', answer(200, { link: 'refused', routes: {} })) === '', 'known already', asks);
    check(await seen('/api/routes/health?agent_id=a1', answer(200, { routes: {} })) === question, 'it is back: look once', asks);
    check(await seen('/api/agents/proxy/a1/configs', answer(200, {})) === question, 'a good answer: look once', asks);
    c._agentLinkSeen('/api/agents/proxy/a1/configs', answer(200, {}));
    await settle();
    check(asks.length === 1, 'not for every answer', asks);
    const loads = tabs;
    await seen(question, answer(200, { ok: true }));
    check(bar === null && !classes.size && tabs === loads + 1, 'gone without a reload, and the tab loads again', [bar, tabs]);

    c._agentLinkSeen('/api/agents/a2/health', answer(200, { ok: false, reason: 'not_post_quantum' }));
    c._agentLinkSeen('/api/x', answer(502, { error: 'down' }));
    now = '';
    c._agentLinkSeen('/api/x', answer(502, { reason: 'not_post_quantum' }));
    await settle();
    check(bar === null, 'another agent, another error, the Host', bar);
    now = 'a1';
    for (const how of ['it is back', 'older encryption accepted']) for (const tab of ['dashboard', 'tls', 'logs', 'services']) {
        vm.runInContext(`_activeTab = '${tab}'`, c);
        await seen(question, answer(200, { ok: false, reason: 'not_post_quantum' }));
        loaded.length = 0;
        if (how === 'it is back') await seen(question, answer(200, { ok: true })); else await bar.button.onclick();
        check(bar === null && loaded.join() === (tab === 'services' ? 'static,tab services,cards' : `static,routes,tab ${tab},cards`), how + ' on ' + tab + ': the numbers and the cards come back too', loaded);
    }
    check(vm.runInContext('_staticLoadedFor', c) === null, 'the static config is read again', 0);
    vm.runInContext("_staticPendingChanges = 2; _staticLoadedFor = 'a1'", c);
    await seen(question, answer(200, { ok: false, reason: 'not_post_quantum' }));
    await seen(question, answer(200, { ok: true }));
    check(vm.runInContext('_staticLoadedFor', c) === 'a1', 'not when it has changes that are not saved', 0);
    loaded.length = 0;
    await seen(question, answer(200, { ok: true }));
    check(!loaded.length, 'a health check that changes nothing loads nothing', loaded);
    now = 'a1';
    draw({}, { ok: true, link: 'pq' });
    check(box.innerHTML.includes('Being checked') && !box.innerHTML.includes('also accepts') && !box.innerHTML.includes('data-agent-link') && !!due, 'a new agent is being checked', box.innerHTML);
    draw({}, { ok: true, link: 'pq', pq_link: 'require' });
    check(box.innerHTML.includes('only sent over') && box.innerHTML.includes('aria-checked="true"') && box.innerHTML.includes('agent-link-name-a1 agent-name-a1'), 'decided meanwhile, and the switch names the agent', box.innerHTML);
    draw({}, { ok: false, error: 'down' });
    check(box.innerHTML.includes('Connection not known') && !box.innerHTML.includes('also accepts') && box.innerHTML.includes('<p class=""></p>'), 'never reached: no guess', box.innerHTML);
    draw({ pq_link: 'require' }, { link: 'pq' });
    active = button;
    await button.onclick();
    check(active === button, 'the focus is back after the question', active);
    yes = false;
    active = button;
    await button.onclick();
    check(active === button, 'and after Cancel', active);
    yes = true;
    draw({ pq_link: 'allow' }, { link: 'pq' });
    active = button;
    draw({ pq_link: 'allow' }, { link: 'pq' });
    check(active === button, 'and when the card is drawn again', active);
    if (fails) process.exit(1);
    console.log('agent link: all checks passed');
};
run();
