import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const read = name => readFileSync(join(root, 'static/js', name), 'utf8');
const cut = (text, from, to) => { const at = text.indexOf(from); if (at < 0) throw new Error('moved: ' + from); return text.slice(at, text.indexOf(to, at)); };
const map = read('routemap.js'), tab = read('dashboard-tab.js'), core = read('core.js');

let fails = 0;
const ok = (what, got, want) => {
    const same = JSON.stringify(got) === JSON.stringify(want);
    console.log(`  ${same ? 'ok  ' : 'FAIL'} ${what}${same ? '' : `: ${JSON.stringify(got)} instead of ${JSON.stringify(want)}`}`);
    if (!same) fails++;
};

const server = {
    down: false, posts: 0, options: [],
    kept: { '': { custom_groups: [{ name: 'Media' }], route_overrides: { web: { display_name: 'Web' } } }, edge: { custom_groups: [], route_overrides: {} } },
    async fetch(url, o) {
        if (server.down) throw new TypeError('Failed to fetch');
        await new Promise(done => setTimeout(done, 3));
        const id = new URL(url, 'http://x').searchParams.get('server') || '';
        if (o?.method === 'POST') {
            server.posts++;
            server.options.push(o);
            const { server: _, ...config } = JSON.parse(o.body);
            if (url.startsWith('/api/dashboard')) server.kept[id] = config;
        }
        const answer = structuredClone(server.kept[id]);
        return { ok: true, status: 200, json: async () => answer };
    },
};

function browser() {
    const toasts = [], input = { value: '' };
    const box = {
        fetch: server.fetch, t: s => s, showToast: (text, kind) => toasts.push(kind), _sayRefused: async r => r, _csrfHeaders: () => ({}),
        document: { querySelector: () => null, getElementById: () => input }, localStorage: { setItem() {} },
        rmRenderGroupsList() {}, rmRenderHiddenList() {}, dashDrawOptions() {}, dashRender() {},
        applyTheme() {}, syncThemeButtons() {},
    };
    const names = Object.keys(box);
    const page = new Function(...names, `
        const window = globalThis.window = {};
        let _rmConfig = { custom_groups: [], route_overrides: {} }, _activeAgent = null, _rmEditingGroupIdx = -1;
        const _rmServerId = () => _activeAgent || '';
        const _dskSections = () => [...(_rmConfig.group_order?.length ? _rmConfig.group_order : ['Media', 'Network', 'Other'])];
        ${cut(map, 'let _rmSaveQueue', 'function _rmProtoRows')}
        ${cut(tab, 'window.rmUnhideRoute', 'let _rmEditRouteId')}
        ${cut(tab, 'async function dashMoveSection', 'function dashSetField')}
        ${cut(tab, 'window.dashResetOrder', 'window.dashSetColumns')}
        ${cut(core, 'let _prefSaveTimer', 'function tmPref(')}
        ${cut(core, 'function tmSetPref', 'function _tmAdoptLocalPrefs')}
        ${cut(core, 'function setTheme(', 'function toggleLangMenu')}
        return { ...window, move: dashMoveSection, pref: tmSetPref, flush: _tmFlushPrefs, theme: setTheme, get config() { return _rmConfig; }, set config(c) { _rmConfig = c; }, on(id) { _activeAgent = id; } };
    `)(...Object.values(box));
    return { page, toasts, input };
}

const a = browser(), b = browser();
for (const w of [a, b]) w.page.config = structuredClone(server.kept['']);

b.input.value = 'Added in B';
await b.page.rmAddCustomGroup();
await a.page.move('Media', 'Network');
ok('a moved section keeps the group of another window', server.kept[''].custom_groups.map(g => g.name), ['Media', 'Added in B']);
ok('the order is saved', server.kept[''].group_order, ['Network', 'Media', 'Other']);
ok('the window knows the new group now', a.page.config.custom_groups.length, 2);

server.kept[''].route_overrides.db = { hidden: true, display_name: 'DB' };
await a.page.dashResetOrder();
ok('a reset removes the order', server.kept[''].group_order, []);
ok('a reset keeps groups and cards of another window', [server.kept[''].custom_groups.length, Object.keys(server.kept[''].route_overrides)], [2, ['web', 'db']]);
const before = server.posts;
await a.page.dashResetOrder();
ok('without an order nothing is saved', server.posts, before);

await a.page.rmUnhideRoute('db');
ok('showing an app again changes only that', server.kept[''].route_overrides, { web: { display_name: 'Web' }, db: { display_name: 'DB' } });
b.page.config = structuredClone(server.kept['']);
server.kept[''].custom_groups.unshift({ name: 'First' });
await b.page.rmDeleteCustomGroup(1);
ok('the group that was clicked is deleted, not the one at its place', server.kept[''].custom_groups.map(g => g.name), ['First', 'Media']);

const moves = [a.page.move('Other', 'Media')];
moves.push(a.page.move('Network', 'Other'), a.page.move('Media', 'Network'));
const last = [...a.page.config.group_order];
await Promise.all(moves);
ok('quick moves are all kept', [server.kept[''].group_order, a.page.config.group_order], [last, last]);

const slow = a.page.move(last[0], last[1]);
const host = a.page.config;
a.page.on('edge');
a.page.config = structuredClone(server.kept.edge);
await slow;
ok('a slow save goes to the server it was made on', [server.kept.edge.group_order, a.page.config.group_order], [undefined, undefined]);
a.page.on(null);
a.page.config = host;

server.down = true;
const was = [...a.page.config.group_order];
await a.page.move(was[0], was[2]);
ok('without a connection the order goes back', a.page.config.group_order, was);
ok('and the page says so', a.toasts, ['error']);
a.input.value = 'Not saved';
await a.page.rmAddCustomGroup();
ok('a group that was not saved stays in the field', a.input.value, 'Not saved');

a.toasts.length = 0;
a.page.pref('contrast', 'high');
a.page.flush();
a.page.theme('light');
await new Promise(done => setTimeout(done, 5));
ok('a lost option is reported', a.toasts, ['error', 'error']);
server.down = false;
server.options.length = 0;
a.page.pref('density', 'compact');
a.page.flush(true);
ok('leaving the page sends what is waiting, also what failed before', JSON.parse(server.options[0]?.body ?? 'null') ?? null, null);
await new Promise(done => setTimeout(done, 8));
ok('it is sent once, and outlives the page', server.options.map(o => [JSON.parse(o.body).ui_prefs, o.keepalive]), [[{ contrast: 'high', density: 'compact' }, true]]);

console.log(fails ? `\n${fails} failed` : '\nall passed');
process.exit(fails ? 1 : 0);
