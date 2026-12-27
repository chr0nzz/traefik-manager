import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const core = readFileSync(join(root, 'static/js/core.js'), 'utf8');
const routes = readFileSync(join(root, 'static/js/routes.js'), 'utf8');
const cut = (text, from, to) => text.slice(text.indexOf(from), text.indexOf(to, text.indexOf(from)));
const list = cut(core, 'let _tlsOptionsCache', 'let _geoEnabled');
const fill = cut(routes, 'let _routeFillToken', 'async function openModal()');

let fails = 0;
const ok = (what, got, want) => {
    const same = JSON.stringify(got) === JSON.stringify(want);
    console.log(`  ${same ? 'ok  ' : 'FAIL'} ${what}${same ? '' : `: ${JSON.stringify(got)} instead of ${JSON.stringify(want)}`}`);
    if (!same) fails++;
};
const wait = () => new Promise(done => setTimeout(done, 5));

function page() {
    const select = {
        dataset: {}, options: [{ value: '' }], at: '',
        get value() { return this.at; },
        set value(v) { this.at = this.options.some(o => o.value === v) ? v : ''; },
        set innerHTML(html) { this.options = [...html.matchAll(/<option value="([^"]*)"/g)].map(m => ({ value: m[1] })); this.at = ''; },
        names() { return this.options.map(o => o.value).filter(Boolean); },
    };
    const server = { names: [], asked: [], hold: null, down: false };
    const none = async () => {};
    const box = {
        document: { getElementById: id => id === 'tlsOptionsProfileSelect' ? select : null },
        fetch: async url => {
            const answer = server.names.map(name => ({ name }));
            server.asked.push(url);
            if (server.hold) await server.hold;
            if (server.down) throw new Error('down');
            return { ok: true, json: async () => answer };
        },
        th: s => s, _esc: s => s, console: { error() {} },
        _ensureServicesList: async () => ({}), _detectServiceRef: () => ({}), _populateServiceRefSelect: none, setServiceRefMode() {},
        _initMiddlewareChips: none, _initEntrypointChips: none, _applyHeadersPreset() {}, _populateConfigFileSelect: none, _loadAgentResolversIntoSelects: none,
    };
    const run = new Function(...Object.keys(box), `let _activeAgent = null;\n${list}\n${fill}\nreturn { open: app => _fillRouteSelects(app, 'http'), agent: id => { _activeAgent = id ? { id } : null; } };`)(...Object.values(box));
    return { select, server, ...run };
}

for (const agent of [null, 'edge']) {
    const where = agent ? 'agent' : 'host';
    const { select, server, open, agent: use } = page();
    use(agent);
    server.names = ['strict'];
    await open(null);
    ok(`${where}: the profiles are listed`, select.names(), ['strict']);
    server.names = ['strict', 'pq-only'];
    await open(null);
    ok(`${where}: a profile added elsewhere is there when the form opens again`, select.names(), ['strict', 'pq-only']);
    ok(`${where}: the right server is asked`, new Set(server.asked).size === 1 && server.asked[0], '/api/tls-options' + (agent ? '?server=edge' : ''));
    await open({ name: 'web', tlsOptionsProfile: 'pq-only' });
    ok(`${where}: the profile of the route is chosen`, select.value, 'pq-only');
    server.names = ['strict'];
    await open(null);
    ok(`${where}: a deleted profile is gone`, select.names(), ['strict']);
}

{
    const { select, server, open } = page();
    server.names = ['strict', 'modern'];
    await open(null);
    let go;
    server.hold = new Promise(done => { go = done; });
    server.names = ['strict', 'modern', 'pq-only'];
    const opened = open({ name: 'web', tlsOptionsProfile: 'strict' });
    await wait();
    ok('before the answer: the known profiles stay', select.names(), ['strict', 'modern']);
    ok('before the answer: the profile of the route is chosen', select.value, 'strict');
    select.value = 'modern';
    go();
    await opened;
    ok('a choice made before the answer stays', [select.value, select.names()], ['modern', ['strict', 'modern', 'pq-only']]);
}

{
    const { select, server, open } = page();
    server.down = true;
    await open({ name: 'web', tlsOptionsProfile: 'strict' });
    ok('without an answer the route keeps its profile', select.value, 'strict');
}

{
    const { select, server, open, agent } = page();
    server.names = ['host-only'];
    await open(null);
    agent('edge');
    let go;
    server.hold = new Promise(done => { go = done; });
    server.names = ['edge-only'];
    const opened = open(null);
    await wait();
    ok('another server: its form never offers the profiles of the last one', select.names(), []);
    go();
    await opened;
    ok('another server: its own profiles', select.names(), ['edge-only']);
}

{
    const { select, server, open } = page();
    let go;
    server.hold = new Promise(done => { go = done; });
    server.names = ['old'];
    const first = open({ name: 'a', tlsOptionsProfile: 'old' });
    await wait();
    server.hold = null;
    server.names = ['old', 'new'];
    await open({ name: 'b', tlsOptionsProfile: 'new' });
    go();
    await first;
    ok('a late answer for the form before changes nothing', [select.value, select.names()], ['new', ['old', 'new']]);
}

console.log(fails ? `\n${fails} failed` : '\nall passed');
process.exit(fails ? 1 : 0);
