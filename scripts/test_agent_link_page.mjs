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
const button = { dataset: {}, focus() {} };
const box = { innerHTML: '', querySelector: () => { const m = box.innerHTML.match(/data-agent-link="(\w+)"/); button.dataset.agentLink = m?.[1]; return m ? button : null; } };
let bar = null, sent = [], tabs = 0, now = 'a1', ok = true;
const main = { insertAdjacentHTML: (_w, html) => { bar = { html, dataset: {}, button: {}, querySelector: () => bar.button, remove() { bar = null; } }; } };
let yes = true;
const asked = [];
const c = vm.createContext({
    decodeURIComponent, encodeURIComponent, JSON, String,
    document: { getElementById: id => (id === 'agentLinkBar' ? bar : id === 'agent-link-a1' ? box : null), querySelector: () => main },
    _serverNow: () => now, _tmAppPath: x => x, _csrfHeaders: () => ({}), _agentRegistry: { a1: {} }, switchTab: () => { tabs++; }, _activeTab: 'services', showToast() {}, pingAgent() {}, _confirmWith: async o => { asked.push(o); return { ok: yes }; },
    t: s => s, th: esc, _esc: esc, _errText: async () => 'no', _netErrText: (_e, s) => s,
    fetch: async (url, init) => { sent.push([url, JSON.parse(init.body).pq_link]); return { ok }; },
});
vm.runInContext(piece(read('core.js'), 'function _agentLinkSeen(', 'function _serverOffline('), c);
vm.runInContext(piece(read('settings-modal.js'), 'function _agentLinkDraw(', 'async function pingAgent('), c);
const draw = (a, d) => { c._agentLinkDraw({ id: 'a1', url: 'https://x', ...a }, d); return box.innerHTML; };
const answer = (status, body) => ({ status, clone: () => ({ json: async () => body }) });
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
    c._agentLinkSeen('/api/agents/a2/health', answer(200, { ok: false, reason: 'not_post_quantum' }));
    c._agentLinkSeen('/api/x', answer(502, { error: 'down' }));
    now = '';
    c._agentLinkSeen('/api/x', answer(502, { reason: 'not_post_quantum' }));
    await settle();
    check(bar === null, 'another agent, another error, the Host', bar);
    if (fails) process.exit(1);
    console.log('agent link: all checks passed');
};
run();
