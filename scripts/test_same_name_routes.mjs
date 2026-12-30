import { readFileSync } from 'node:fs';
import { finderPrelude, i18nPrelude } from './i18n_test_prelude.mjs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const read = name => readFileSync(join(root, 'static', 'js', name), 'utf8');
const routes = read('routes.js'), editor = read('static-config.js'), certs = read('certs.js');
const coreJs = readFileSync(join(root, 'static', 'js', 'core.js'), 'utf8');
const part = (src, from, to) => src.slice(src.indexOf(from), src.indexOf(to, src.indexOf(from)));

let failed = 0;
function check(ok, label, got) {
    if (ok) return;
    failed++;
    console.error('FAIL ' + label + (got === undefined ? '' : ': ' + JSON.stringify(got)));
}

const apps = ['http', 'tcp', 'udp'].map(protocol => ({ id: 'web', name: 'web', protocol, enabled: true, configFile: protocol + '.yml' }));
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);

function harness() {
    const state = { sent: [], menu: { style: {}, innerHTML: '' }, opened: [], cards: [] };
    for (const app of apps) state.cards.push({ app, dataset: { configfile: app.configFile, protocol: app.protocol }, box: { checked: false }, style: {},
                                               classList: { toggle() {} }, querySelector() { return this.box; } });
    const api = new Function('state', 'apps', `
        ${i18nPrelude()}
        const window = { _lastRenderedApps: apps, innerHeight: 900 }, APP_DATA = [];
        const CSS = { escape: s => s };
        const document = {
            querySelector: sel => {
                if (sel.startsWith('meta')) return { content: 'tok' };
                const key = (/data-key="([^"]*)"/.exec(sel) || [])[1];
                return state.cards.find(c => routeKey(c.app) === key) || null;
            },
            getElementById: id => id === 'routeActionsMenu' ? state.menu : null,
        };
        const _activeAgent = null, setTimeout = () => {};
        const _routeCertOption = async () => null, _confirmWith = async () => ({ ok: true }), _confirmWordFor = s => s;
        const tmWebUrl = String, _esc = String, _jsArg = v => "'" + v + "'";
        const showToast = () => {}, refreshRoutes = () => {}, fetchNotifications = () => {}, _errText = async () => 'x', _netErrText = e => String(e), _notice = async () => {};
        const openRouteDetail = (...a) => state.opened.push(a), showRoutesNamed = () => {};
        ${finderPrelude()}
        ${part(coreJs, 'function openRoute(', '\nfunction switchTab(')}
        const _csrfHeaders = () => ({});
        const answer = { ok: false, json: async () => ({ ok: true }) };
        const fetch = async (url, init) => { state.sent.push([url, JSON.parse(init.body)]); return { ok: true, json: async () => ({ ok: true }) }; };
        const agentFetch = async (url, init) => { state.sent.push([url, init ? JSON.parse(init.body) : null]); return answer; };
        let _routeYamlId = '', _routeYamlFile = '', _routeYamlFingerprints = {};
        ${part(routes, 'async function deleteRoute(', 'function _clearRouteViews(')}
        ${part(routes, 'let _routeMenuCard', 'function _closeRouteMenu(')}
        const _closeRouteMenu = () => {};
        ${part(routes, 'let _bulkMode', 'function toggleRouteView(')}
        ${part(routes, 'function openRouteDetailFromCard(', 'let _liveRoutersCache')}
        ${part(editor, 'function _routeYamlQuery(', 'async function openRouteYamlEditor(')}
        ${part(editor, 'async function openRouteYamlEditor(', '\n}\n')}
        }
        ${part(editor, 'async function _postRouteYaml(', '\n}\n')}
        }
        const tick = card => { window.event = { target: { closest: () => card } }; toggleBulkSelect(routeKey(card.app)); window.event = undefined; };
        const press = name => eval(new RegExp('onclick="_closeRouteMenu\\\\(\\\\);(' + name + '\\\\([^"]*\\\\))"').exec(state.menu.innerHTML)[1]);
        return { tick, _openRouteMenu, toggleBulkSelect, bulkDisable, press, _postRouteYaml, openRouteDetailFromCard, routeKey, size: () => _bulkSelected.size };
    `)(state, apps);
    return { state, api };
}

for (const app of apps) {
    const { state, api } = harness();
    const btn = { closest: () => null, getAttribute: n => n === 'data-app' ? JSON.stringify(app) : '', getBoundingClientRect: () => ({ right: 500, bottom: 10, top: 0 }) };
    api._openRouteMenu({ stopPropagation() {} }, btn);
    await api.press('openRouteYamlEditor');
    check(state.sent[0][0] === '/api/routes/web/raw?protocol=' + app.protocol + '&configFile=' + app.configFile, 'the editor asks for the type and the file', state.sent);
    await api._postRouteYaml('x: 1', {});
    check(state.sent[1][1].protocol === app.protocol && state.sent[1][1].configFile === app.configFile, 'the editor saves the type and the file', state.sent);
    api.openRouteDetailFromCard({ getAttribute: n => ({ 'data-key': api.routeKey(app) })[n] });
    check(state.opened[0][2] === app, 'the details are of the card', state.opened);
}

{
    const { state, api } = harness();
    for (const card of state.cards) api.tick(card);
    check(api.size() === 3 && state.cards.every(c => c.box.checked), 'every card is its own selection', api.size());
    api.toggleBulkSelect(api.routeKey(apps.find(a => a.protocol === 'http')));
    await api.bulkDisable();
    check(same(state.sent.map(s => [s[1].protocol, s[1].configFile, s[1].enable]), [['tcp', 'tcp.yml', false], ['udp', 'udp.yml', false]]), 'bulk disable names the type and the file', state.sent);
}

check((routes.match(/toggleRoute\(\$\{_jsArg\(app\.id\)\},\$\{enabled\},false,\$\{_jsArg\(proto\)\},\$\{_jsArg\(app\.configFile \|\| ''\)\}\)/g) || []).length === 3 && !/toggleRoute\(\$\{_jsArg\(app\.id\)\},\$\{enabled\}\)/.test(routes), 'every switch names the type');
check(/_editedProtocol = app\.protocol/.test(part(routes, 'async function handleEdit(', '\n}\n')), 'the form keeps the type it was opened with');
check(/fd\.append\('originalProtocol', _editedProtocol\)/.test(routes) && /fd\.append\('originalConfigFile', _editedFile\)/.test(routes), 'the form sends the type and the file it was opened with');

{
    const run = new Function('apps', `
        const window = { _lastRenderedApps: apps };
        const _tlsSrv = () => '', _loadCertManage = async () => ({ available: true }), _certKey = c => c.main;
        const cert = { main: 'a.example.com', resolver: 'le', unused: true };
        const fetch = async () => ({ ok: true, json: async () => ({ unused_known: true, certs: [cert] }) }), agentFetch = fetch;
        ${finderPrelude()}
        ${part(certs, 'async function _certsForRoutes(', '\n}\n')}
        }
        return _certsForRoutes;
    `);
    const http = { id: 'web', protocol: 'http', tls: true, rule: 'Host(`a.example.com`)' }, tcp = { id: 'web', protocol: 'tcp', rule: 'HostSNI(`*`)' };
    check((await run([http])([http])).length === 1, 'the certificate of a deleted route is offered');
    check((await run([http, tcp])([http])).length === 0, 'no certificate is offered while a route keeps the name');
    check((await run([tcp, http])([http, tcp])).length === 1, 'it is offered when both go');
}

{
    const page = new Function('server', `let _activeAgent = server; const window = {};
        ${finderPrelude()}
        return { routeKey, tagRoutes, findRoute, findRoutes, go: to => { _activeAgent = to; } };`)(null);
    const row = (protocol, configFile, more) => ({ id: 'web', name: 'web', protocol, configFile, enabled: true, ...more });
    const pool = page.tagRoutes([row('http', 'a.yml'), row('tcp', 'a.yml'), row('http', 'b.yml'), row('http', 'b.yml', { enabled: false }), row('http', 'c.yml'), row('http', 'c.yml')]);
    const keys = pool.map(page.routeKey);
    check(new Set(keys).size === pool.length, 'every route has its own key', keys);
    check(keys.every((key, i) => page.findRoute(key, pool) === pool[i]), 'a key finds its route');
    check(page.findRoute({ name: 'web@file' }, pool) === null && page.findRoute({ name: 'web', protocol: 'http' }, pool) === null, 'a name that fits several routes finds none');
    check(page.findRoute({ name: 'web@file', protocol: 'TCP' }, pool) === pool[1], 'a name and a type find one route');
    check(page.findRoutes({ name: 'web@docker' }, pool).length === 0, 'another provider is another route');
    const on = keys[2], off = { ...pool[2], enabled: false };
    check(page.findRoute(on, [off]) === off, 'a route that was switched off meanwhile is still found');
    page.go({ id: 'a1' });
    check(page.findRoutes(keys[0], pool).length === 0, 'a key of another server finds nothing');
}

if (failed) process.exit(1);
console.log('ok');
