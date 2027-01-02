import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'sw.js'), 'utf8');
const NAME = src.match(/CACHE_NAME = '([^']+)'/)[1];

let fails = 0;
const ok = (cond, what) => { if (!cond) { fails++; console.error('FAIL', what); } };

function worker(base, answer, before = {}, scope = '/static/') {
    const stores = new Map(Object.entries(before).map(([name, urls]) => [name, new Map(urls.map(u => [u, 'old ' + u]))]));
    const open = name => { if (!stores.has(name)) stores.set(name, new Map()); return stores.get(name); };
    const caches = {
        keys: async () => [...stores.keys()],
        delete: async name => stores.delete(name),
        match: async request => { for (const s of stores.values()) if (s.has(request.url)) return s.get(request.url); return undefined; },
        open: async name => { const s = open(name); return {
            put: async (request, response) => { s.set(request.url, response); },
            keys: async () => [...s.keys()].map(url => ({ url, method: 'GET' })),
            delete: async request => s.delete(request.url),
        }; },
    };
    const handlers = {};
    const self = {
        registration: { scope: 'https://tm.test' + base + scope }, location: new URL('https://tm.test' + base + '/static/sw.js'),
        clients: { claim: async () => {} }, skipWaiting() {}, addEventListener: (name, fn) => { handlers[name] = fn; },
    };
    new Function('self', 'caches', 'fetch', src)(self, caches, answer);
    const ask = async (url, method = 'GET', mode = 'cors') => {
        let answered;
        handlers.fetch({ request: { url, method, mode }, respondWith: p => { answered = p; } });
        const got = answered && await answered.catch(() => 'failed');
        await new Promise(r => setTimeout(r, 0));
        return got;
    };
    const activate = async () => { let work; handlers.activate({ waitUntil: p => { work = p; } }); await work; };
    return { ask, activate, stored: () => [...stores.values()].flatMap(s => [...s.keys()]), names: () => [...stores.keys()] };
}

const good = async request => ({ status: 200, redirected: false, body: request.url, clone() { return this; } });

for (const base of ['', '/tm', '/a/static']) {
    const at = path => 'https://tm.test' + base + path;
    const w = worker(base, good);
    for (const url of [at('/api/routes'), at('/api/settings'), at('/'), at('/login'), at('/save'), 'https://other.test/static/x.png', 'https://other.test' + base + '/static/app.js']) {
        ok(await w.ask(url) === undefined, `${url} is left to the browser`);
    }
    ok(await w.ask(at('/static/app.js'), 'POST') === undefined, 'a POST is left to the browser');
    ok((await w.ask(at('/static/app.js?v=1'))).status === 200, 'a static file is answered');
    ok(w.stored().join() === at('/static/app.js?v=1'), `${base}: stored ${w.stored()}`);

    const old = worker(base, good, { 'traefik-manager-v1.0.0': [at('/static/old.js')], [NAME]: [at('/api/agents'), at('/'), at('/static/app.js')] });
    await old.activate();
    ok(old.names().join() === NAME && old.stored().join() === at('/static/app.js'), `${base}: an update keeps ${old.stored()}`);

    const offline = worker(base, async () => { throw new TypeError('offline'); }, { [NAME]: [at('/static/app.js')] });
    ok(await offline.ask(at('/static/app.js')) === 'old ' + at('/static/app.js'), 'the stored file is used without a network');
    ok(await offline.ask(at('/static/none.js')) === 'failed', 'a file that is not stored fails');

    const moved = worker(base, async () => ({ status: 421 }), { [NAME]: [at('/static/app.js')] });
    ok(await moved.ask(at('/static/app.js')) === 'old ' + at('/static/app.js') && (await moved.ask(at('/static/none.js'))).status === 421 && moved.stored().length === 1, 'the stored file is used while Traefik refuses the old connection');

    for (const [answers, want, times] of [[[200], 200, 1], [[421, 200], 200, 2], [[421, 421, 200], 421, 2], [[502], 502, 1]]) {
        const asked = [], page = worker(base, async request => { asked.push(request.method + ' ' + request.url); return { status: answers[asked.length - 1], redirected: false, clone() { return this; } }; }, {}, '/');
        ok((await page.ask(at('/'), 'GET', 'navigate')).status === want && asked.length === times && page.stored().length === 0, `a page answered with ${answers}: asked ${asked.length} times, ${page.stored().length} stored`);
        ok(await page.ask(at('/login'), 'POST', 'navigate') === undefined && await page.ask(at('/api/routes')) === undefined && await page.ask(at('/api/routes'), 'POST') === undefined && asked.length === times, 'a form and the requests of a page are left to the browser');
    }
    const down = worker(base, async () => { throw new TypeError('offline'); }, {}, '/');
    ok(await down.ask(at('/'), 'GET', 'navigate') === 'failed', 'without a connection the browser shows its own error');
    ok((await worker(base, good, {}, '/').ask(at('/static/app.js'))).status === 200, 'static files with the wider scope');

    for (const odd of [{ status: 404 }, { status: 503 }, { status: 206 }, { status: 200, redirected: true }]) {
        const bad = worker(base, async () => ({ redirected: false, clone() { return this; }, ...odd }));
        await bad.ask(at('/static/app.js'));
        ok(bad.stored().length === 0, `${JSON.stringify(odd)} is not stored`);
    }
}

if (fails) process.exit(1);
console.log('service worker: ok');
