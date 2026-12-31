import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'core.js'), 'utf8');
let fails = 0;
const check = (ok, label, got) => { if (!ok) { fails++; console.error('FAIL', label, JSON.stringify(got)); } };
const from = src.indexOf('const _tmWay = {'), end = src.indexOf('\n})();', from) + 6;
const channels = [];

function tab(status) {
    const timers = [], asked = [], heard = {}, focused = [], sent = [];
    const nodes = new Map();
    const c = vm.createContext({
        Promise, TypeError, Number, Math, String, URL, clearTimeout: () => { timers.length = 0; }, setTimeout: (fn, ms) => { timers.push({ fn, ms }); return timers.length; },
        BroadcastChannel: class { constructor() { channels.push(this); } postMessage(data) { channels.filter(o => o !== this).forEach(o => o.onmessage?.({ data })); } },
        localStorage: { getItem: () => '20' }, document: { getElementById: id => nodes.get(id) || null, addEventListener: (kind, fn) => { heard[kind] = fn; }, removeEventListener: kind => { delete heard[kind]; }, createElement: () => ({ attrs: {}, setAttribute(k, v) { this.attrs[k] = v; }, firstElementChild: { focus() { focused.push(1); }, contains: x => x === 'inside' }, remove() { nodes.delete(this.id); } }), body: { appendChild: n => nodes.set(n.id, n) } },
        tmHtml: html => ({ html }), t: s => s, th: (s, v) => s.replace('{time}', (v || {}).time).replace('{text}', (v || {}).text?.html), tn: (a, b, n) => (n === 1 ? a : b).replace('{n}', n), tmNumber: String, tmUrl: u => u, _tmCounted: f => f(), _afterUnavailable() {}, _tmLockedShown: false, _tmAppPath: p => p, _tmHandleAuthLoss() {},
        window: { fetch: async (url, init) => { const s = status(url); asked.push(url); sent.push(init); return { status: s, ok: s === 200 }; }, location: { origin: 'https://tm.test', pathname: '/' } },
    });
    vm.runInContext(src.slice(from, end), c);
    return { c, timers, asked, sent, heard, focused, nodes, soon: async () => { for (let i = 0; i < 10; i++) await null; const at = timers.findIndex(x => x.ms === 3000); if (at >= 0) await timers.splice(at, 1)[0].fn(); for (let i = 0; i < 10; i++) await null; }, get: (url, method) => c.window.fetch(url, { method }).then(r => r.status, () => 'quiet'), again: () => vm.runInContext('_tmWayAgain()', c) };
}

let now = 200;
const one = tab(() => now), two = tab(() => now);
check(await one.get('/api/a') === 200 && !one.nodes.size, 'nothing happens while all is well', '');
now = 421;
const short = one.get('/api/once', 'POST');
for (let i = 0; i < 10; i++) await null;
check(!one.nodes.size && !two.nodes.size, 'one refused request opens nothing yet', [...one.nodes.keys()]);
now = 200;
await one.soon();
check(await short === 200 && !one.nodes.size && one.asked.filter(u => u === '/api/once').length === 2 && one.sent.at(-1).method === 'POST', 'after a few seconds it is sent again, and the page notices nothing', one.asked);
now = 421;
const both = [one.get('/api/b'), one.get('/api/b2')];
await one.soon();
check(one.asked.filter(u => u.startsWith('/api/way/')).length === 2, 'several refused requests are looked into once', one.asked);
check((await Promise.all(both)).every(s => s === 421) && one.nodes.has('tmWayLost') && two.nodes.has('tmWayLost'), 'a 421 is said in every tab', [...two.nodes.keys()]);
const before = [one.asked.length, two.asked.length];
for (let i = 0; i < 5; i++) { await one.get('/api/poll'); await two.get('/api/poll'); }
check(one.asked.length === before[0] && two.asked.length === before[1] && await two.get('/x') === 'quiet', 'no tab asks anything, or the old connection would never end', [one.asked, two.asked]);
check(one.timers.length === 1 && one.timers[0].ms === 28000 && one.nodes.get('tmWayLost').innerHTML.includes('about 1 minute'), 'it waits longer than Traefik keeps a silent connection', one.timers);
const lost = one.nodes.get('tmWayLost');
check(lost.attrs['aria-modal'] === 'true' && lost.innerHTML.includes('Misdirected Request') && lost.innerHTML.includes('wildcard') && lost.innerHTML.includes('old connection'), 'the window says what to do and what a reload shows', lost.innerHTML);
let held = 0;
const count = one.focused.length;
one.heard.keydown({ type: 'keydown', key: 'Tab', preventDefault() { held++; } });
one.heard.focusin({ type: 'focusin', target: 'outside' });
one.heard.focusin({ type: 'focusin', target: 'inside' });
one.heard.keydown({ type: 'keydown', key: 'a', preventDefault() { held++; } });
check(held === 1 && one.focused.length === count + 2, 'the focus stays inside', [held, one.focused.length - count]);
let back = false;
one.again().then(() => { back = true; });
await one.timers[0].fn();
check(one.nodes.has('tmWayLost') && !back && one.asked.length === before[0] + 1, 'still 421: it waits again', one.asked);
now = 401;
await one.timers.at(-1).fn();
await Promise.resolve();
check(!Object.keys(one.heard).length, 'afterwards Tab works as before', Object.keys(one.heard));
check(!one.nodes.size && !two.nodes.size && back, 'the page comes back by itself, in every tab', [...one.nodes.keys(), ...two.nodes.keys(), back]);
now = 200;
check(await two.get('/api/c') === 200, 'and asks again', '');
if (fails) process.exit(1);
console.log('lost contact: all checks passed');
