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
    const timers = [], asked = [];
    const nodes = new Map();
    const c = vm.createContext({
        Promise, TypeError, Number, Math, String, URL, clearTimeout: () => { timers.length = 0; }, setTimeout: (fn, ms) => { timers.push({ fn, ms }); return timers.length; },
        BroadcastChannel: class { constructor() { channels.push(this); } postMessage(data) { channels.filter(o => o !== this).forEach(o => o.onmessage?.({ data })); } },
        localStorage: { getItem: () => '20' }, document: { getElementById: id => nodes.get(id) || null, createElement: () => ({ setAttribute() {}, firstElementChild: { focus() {} }, remove() { nodes.delete(this.id); } }), body: { appendChild: n => nodes.set(n.id, n) } },
        t: s => s, th: (s, v) => s.replace('{time}', (v || {}).time), tn: (a, b, n) => (n === 1 ? a : b).replace('{n}', n), tmNumber: String, tmUrl: u => u, _tmCounted: f => f(), _afterUnavailable() {}, _tmLockedShown: false, _tmAppPath: p => p, _tmHandleAuthLoss() {},
        window: { fetch: async url => { asked.push(url); return { status: status(), ok: status() === 200 }; }, location: { origin: 'https://tm.test', pathname: '/' } },
    });
    vm.runInContext(src.slice(from, end), c);
    return { c, timers, asked, nodes, get: url => c.window.fetch(url).then(r => r.status, () => 'quiet'), again: () => vm.runInContext('_tmWayAgain()', c) };
}

let now = 200;
const one = tab(() => now), two = tab(() => now);
check(await one.get('/api/a') === 200 && !one.nodes.size, 'nothing happens while all is well', '');
now = 421;
check(await one.get('/api/b') === 421 && one.nodes.has('tmWayLost') && two.nodes.has('tmWayLost'), 'a 421 is said in every tab', [...two.nodes.keys()]);
const before = [one.asked.length, two.asked.length];
for (let i = 0; i < 5; i++) { await one.get('/api/poll'); await two.get('/api/poll'); }
check(one.asked.length === before[0] && two.asked.length === before[1] && await two.get('/x') === 'quiet', 'no tab asks anything, or the old connection would never end', [one.asked, two.asked]);
check(one.timers.length === 1 && one.timers[0].ms === 28000 && one.nodes.get('tmWayLost').innerHTML.includes('about 1 minute'), 'it waits longer than Traefik keeps a silent connection', one.timers);
let back = false;
one.again().then(() => { back = true; });
await one.timers[0].fn();
check(one.nodes.has('tmWayLost') && !back && one.asked.length === before[0] + 1, 'still 421: it waits again', one.asked);
now = 401;
await one.timers.at(-1).fn();
await Promise.resolve();
check(!one.nodes.size && !two.nodes.size && back, 'the page comes back by itself, in every tab', [...one.nodes.keys(), ...two.nodes.keys(), back]);
now = 200;
check(await two.get('/api/c') === 200, 'and asks again', '');
if (fails) process.exit(1);
console.log('lost contact: all checks passed');
