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
    down: false, posts: 0, options: [], steps: [],
    kept: { '': { custom_groups: [{ name: 'Media' }], route_overrides: { web: { display_name: 'Web' } } }, edge: { custom_groups: [], route_overrides: {} } },
    async fetch(url, o) {
        const step = o?.method === 'POST' ? server.steps.shift() : null;
        if (step) await step;
        if (server.down || step?.lost) throw new TypeError('Failed to fetch');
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
    const toasts = [], kept = { waiting: {} }, input = { value: '', focus() {}, select() {} };
    const box = {
        fetch: server.fetch, th: s => s, tmDigits: n => n, _esc: s => s, RM_GROUP_COLORS: ['red'], TMLook: { wait: prefs => { kept.waiting = { ...prefs }; } }, t: s => s, showToast: (text, kind) => toasts.push(kind), _sayRefused: async r => r, _csrfHeaders: () => ({}),
        document: { querySelector: () => null, getElementById: () => input }, localStorage: { setItem() {} },
        rmRenderHiddenList() {}, dashDrawOptions() {}, dashRender() {},
        applyTheme() {}, syncThemeButtons() {},
    };
    const names = Object.keys(box);
    const page = new Function(...names, `
        const window = globalThis.window = {};
        let _rmConfig = { custom_groups: [], route_overrides: {} }, _activeAgent = null;
        const _rmServerId = () => _activeAgent || '';
        const _dskSections = () => [...(_rmConfig.group_order?.length ? _rmConfig.group_order : ['Media', 'Network', 'Other'])];
        ${cut(map, 'let _rmSaveQueue', 'function _rmProtoRows')}
        ${cut(tab, 'let _rmEditingGroupIdx', 'window.rmOpenGroupsModal')}
        ${cut(tab, 'window.rmUnhideRoute', 'let _rmEditRouteId')}
        ${cut(tab, 'async function dashMoveSection', 'function dashSetField')}
        ${cut(tab, 'window.dashResetOrder', 'window.dashSetColumns')}
        ${cut(core, 'let _prefSaveTimer', 'function tmPref(')}
        ${cut(core, 'function tmSetPref', 'function _tmAdoptLocalPrefs')}
        ${cut(core, 'function setTheme(', 'function toggleLangMenu')}
        return { ...window, move: dashMoveSection, pref: tmSetPref, flush: _tmFlushPrefs, theme: setTheme, list: rmRenderGroupsList, reader: rmConfigReader, back: _tmPageBack, get config() { return _rmConfig; }, set config(c) { _rmConfig = c; }, on(id) { _activeAgent = id; } };
    `)(...Object.values(box));
    return { page, toasts, input, kept };
}

const a = browser(), b = browser();
for (const w of [a, b]) { w.page.config = structuredClone(server.kept['']); w.page.list(); }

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
b.page.list();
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

await Promise.all([a.page.move(was[0], was[1]), a.page.move(was[2], was[0])]);
ok('two moves without a connection go back to the saved order', a.page.config.group_order, was);

server.down = false;
server.kept[''] = { custom_groups: ['X', 'Y', 'Z'].map(name => ({ name })), route_overrides: {} };
for (const w of [a, b]) { w.page.config = structuredClone(server.kept['']); w.page.list(); }
await b.page.rmDeleteCustomGroup(0);
await a.page.move('Media', 'Network');
await a.page.rmDeleteCustomGroup(0);
ok('after a save the list has the groups of now, the first one is Y', server.kept[''].custom_groups.map(g => g.name), ['Z']);

const lost = () => Object.assign(new Promise(done => setTimeout(done, 5)), { lost: true });
server.steps = [null, lost()];
a.input.value = 'Kept';
const added = a.page.rmAddCustomGroup();
await Promise.all([added, a.page.move('Network', 'Media')]);
ok('a save that worked is known although the next one failed', a.page.config.custom_groups.map(g => g.name), ['Z', 'Kept']);

const adopt = a.page.reader(), old = structuredClone(a.page.config);
await a.page.move('Network', 'Media');
const order = [...a.page.config.group_order];
adopt(old);
ok('a refresh from before the save does not bring the old order back', a.page.config.group_order, order);
const later = a.page.reader();
later({ ...old, custom_groups: [] });
ok('a refresh from after the save counts', a.page.config.custom_groups, []);

server.kept[''] = { custom_groups: [], route_overrides: {}, group_order: ['Media', 'Network', 'Other'] };
server.kept.edge = { custom_groups: [{ name: 'Edge' }], route_overrides: {}, group_order: ['Other', 'Network', 'Media'] };
a.page.config = structuredClone(server.kept['']);
server.steps = [new Promise(done => setTimeout(done, 25))];
const onHost = a.page.move('Media', 'Network');
a.page.on('edge');
a.page.config = { custom_groups: [], route_overrides: {} };
a.page.reader()(structuredClone(server.kept.edge));
ok('an agent is read while a save of the host is open', a.page.config.group_order, ['Other', 'Network', 'Media']);
await onHost;
ok('and keeps its own when that save ends', [a.page.config.group_order, server.kept[''].group_order], [['Other', 'Network', 'Media'], ['Network', 'Media', 'Other']]);

a.page.on(null);
a.page.config = { custom_groups: [], route_overrides: {} };
server.steps = [Object.assign(new Promise(done => setTimeout(done, 15)), { lost: true })];
const failing = a.page.move('Media', 'Network');
a.page.reader()(structuredClone(server.kept['']));
await failing;
ok('a config read during a save that fails is used', a.page.config.group_order, ['Network', 'Media', 'Other']);

server.kept[''].group_order = ['Media', 'Network', 'Other'];
a.page.config = structuredClone(server.kept['']);
const during = a.page.move('Media', 'Other');
const slowRead = a.page.reader(), early = structuredClone(server.kept['']);
await during;
slowRead(early);
ok('a refresh that started during a save and ends after it does not bring the old order back', a.page.config.group_order, ['Network', 'Other', 'Media']);
server.kept[''].group_order = ['Network', 'Media', 'Other'];
a.page.config = structuredClone(server.kept['']);

server.down = true;
a.input.value = 'Never';
await Promise.all([a.page.move('Network', 'Media'), a.page.rmAddCustomGroup()]);
ok('a move and a group without a connection: the saved order is back', a.page.config.group_order, ['Network', 'Media', 'Other']);
await Promise.all([a.page.rmAddCustomGroup(), a.page.move('Network', 'Media')]);
ok('the same the other way round', [a.page.config.group_order, a.page.config.custom_groups], [['Network', 'Media', 'Other'], []]);
server.down = false;

const settled = () => new Promise(done => setTimeout(done, 40));
const sent = () => server.options.filter(o => o.body.includes('ui_prefs')).map(o => JSON.parse(o.body).ui_prefs);
a.toasts.length = 0;
server.down = true;
a.page.pref('contrast', 'high');
ok('a new option waits in the tab until it is saved', a.kept.waiting, { contrast: 'high' });
a.page.flush();
a.page.theme('light');
await settled();
ok('a lost option is reported', a.toasts, ['error', 'error']);
ok('and not sent again later', a.kept.waiting, {});
server.down = false;

server.options.length = 0;
server.steps = [new Promise(done => setTimeout(done, 15))];
a.page.pref('contrast', 'high');
a.page.flush();
await Promise.resolve();
await Promise.resolve();
a.page.pref('contrast', 'normal');
a.page.flush();
ok('the newest value waits', a.kept.waiting, { contrast: 'normal' });
await settled();
ok('options are saved in their order', sent(), [{ contrast: 'high' }, { contrast: 'normal' }]);
ok('nothing waits any more', a.kept.waiting, {});

server.options.length = 0;
server.steps = [lost()];
a.page.pref('contrast', 'high');
a.page.flush();
await Promise.resolve();
await Promise.resolve();
a.page.pref('density', 'compact');
a.toasts.length = 0;
a.page.flush(true);
await settled();
ok('leaving the page sends all that is not saved yet', [sent(), server.options[0].keepalive], [[{ contrast: 'high', density: 'compact' }], true]);
ok('without a message', a.toasts, []);
a.page.back();
await settled();

server.options.length = 0;
a.page.pref('contrast', 'high');
a.page.flush();
a.page.pref('contrast', 'normal');
a.page.flush(true);
await settled();
ok('an older value is never sent after the newest', sent(), [{ contrast: 'normal' }]);
a.page.back();

console.log(fails ? `\n${fails} failed` : '\nall passed');
process.exit(fails ? 1 : 0);
