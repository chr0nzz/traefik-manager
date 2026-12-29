import { readFileSync } from 'node:fs';
import { i18nPrelude } from './i18n_test_prelude.mjs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const read = name => readFileSync(join(root, 'static', 'js', name), 'utf8');
const routes = read('routes.js'), editor = read('static-config.js'), certs = read('certs.js');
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
                const proto = (/data-protocol="([^"]*)"/.exec(sel) || [])[1];
                return state.cards.find(c => proto === undefined || c.dataset.protocol === proto) || null;
            },
            getElementById: id => id === 'routeActionsMenu' ? state.menu : null,
        };
        const _activeAgent = null, setTimeout = () => {};
        const _routeCertOption = async () => null, _confirmWith = async () => ({ ok: true }), _confirmWordFor = s => s;
        const tmWebUrl = String, _esc = String, _jsArg = v => "'" + v + "'";
        const showToast = () => {}, refreshRoutes = () => {}, fetchNotifications = () => {}, _errText = async () => 'x', _netErrText = e => String(e), _notice = async () => {};
        const openRouteDetail = (...a) => state.opened.push(a);
        const _csrfHeaders = () => ({});
        const answer = { ok: false, json: async () => ({ ok: true }) };
        const fetch = async (url, init) => { state.sent.push([url, JSON.parse(init.body)]); return { ok: true, json: async () => ({ ok: true }) }; };
        const agentFetch = async (url, init) => { state.sent.push([url, init ? JSON.parse(init.body) : null]); return answer; };
        let _routeYamlId = '', _routeYamlFile = '', _routeYamlFingerprints = {};
        ${part(routes, 'async function deleteRoute(', 'function _clearRouteViews(')}
        ${part(routes, 'let _routeMenuCard', 'function _closeRouteMenu(')}
        const _closeRouteMenu = () => {};
        ${part(routes, 'let _bulkMode', 'function toggleRouteView(')}
        ${part(routes, 'function openRouteDetailFromCard(', 'function _openRouteByName(')}
        ${part(editor, 'function _routeYamlQuery(', 'async function openRouteYamlEditor(')}
        ${part(editor, 'async function openRouteYamlEditor(', '\n}\n')}
        }
        ${part(editor, 'async function _postRouteYaml(', '\n}\n')}
        }
        const tick = card => { window.event = { target: { closest: () => card } }; toggleBulkSelect(card.app.id, true); window.event = undefined; };
        const press = name => eval(new RegExp('onclick="_closeRouteMenu\\\\(\\\\);(' + name + '\\\\([^"]*\\\\))"').exec(state.menu.innerHTML)[1]);
        return { tick, _openRouteMenu, toggleBulkSelect, bulkDisable, press, _postRouteYaml, openRouteDetailFromCard, size: () => _bulkSelected.size };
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
    api.openRouteDetailFromCard({ getAttribute: n => ({ 'data-routekey': 'web', 'data-protocol': app.protocol })[n] });
    check(state.opened[0][2] === app, 'the details are of the card', state.opened);
}

{
    const { state, api } = harness();
    for (const card of state.cards) api.tick(card);
    check(api.size() === 3 && state.cards.every(c => c.box.checked), 'every card is its own selection', api.size());
    api.toggleBulkSelect('web', true, 'http');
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
        ${part(certs, 'async function _certsForRoutes(', '\n}\n')}
        }
        return _certsForRoutes;
    `);
    const http = { id: 'web', protocol: 'http', tls: true, rule: 'Host(`a.example.com`)' }, tcp = { id: 'web', protocol: 'tcp', rule: 'HostSNI(`*`)' };
    check((await run([http])(['web'])).length === 1, 'the certificate of a deleted route is offered');
    check((await run([http, tcp])(['web'])).length === 0, 'no certificate is offered while a route keeps the name');
    check((await run([tcp, http])(['web', 'web'])).length === 1, 'it is offered when both go');
}

if (failed) process.exit(1);
console.log('ok');
