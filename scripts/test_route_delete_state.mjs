import { readFileSync } from 'node:fs';
import { i18nPrelude } from './i18n_test_prelude.mjs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'routes.js'), 'utf8');
const part = (from, to) => src.slice(src.indexOf(from), src.indexOf(to));

let failed = 0;
function check(ok, label, got) {
    if (ok) return;
    failed++;
    console.error('FAIL ' + label + (got === undefined ? '' : ': ' + JSON.stringify(got)));
}

const apps = [
    { id: 'web', name: 'web', protocol: 'http', enabled: true, configFile: 'live.yml' },
    { id: 'web', name: 'web', protocol: 'tcp', enabled: true, configFile: 'stream.yml' },
    { id: 'web', name: 'web', protocol: 'udp', enabled: true, configFile: 'stream.yml' },
    { id: 'web', name: 'web', protocol: 'tcp', enabled: false, configFile: 'paused.yml' },
];

function harness() {
    const state = { sent: [], toggled: [], menu: { style: {}, innerHTML: '' }, cards: [] };
    for (const app of apps) {
        state.cards.push({ rid: app.id, enabled: String(app.enabled), dataset: { configfile: app.configFile, protocol: app.protocol },
                           box: { checked: false }, style: {}, classList: { toggle() {} }, querySelector() { return this.box; } });
    }
    const api = new Function('state', 'apps', `
        ${i18nPrelude()}
        const window = { _lastRenderedApps: apps, innerHeight: 900 };
        const CSS = { escape: s => s };
        const document = {
            querySelector: sel => {
                if (sel.startsWith('meta')) return { content: 'tok' };
                const rid = /data-rid="([^"]*)"/.exec(sel)[1], on = (/data-enabled="([^"]*)"/.exec(sel) || [])[1], proto = (/data-protocol="([^"]*)"/.exec(sel) || [])[1];
                return state.cards.find(c => c.rid === rid && (on === undefined || c.enabled === on) && (proto === undefined || c.dataset.protocol === proto)) || null;
            },
            getElementById: id => id === 'routeActionsMenu' ? state.menu : null,
        };
        const _activeAgent = { id: 'a1' };
        const _routeCertOption = async () => null, _confirmWith = async () => ({ ok: true }), _confirmWordFor = s => s;
        const _esc = String, _jsArg = v => "'" + v + "'";
        const showToast = () => {}, refreshRoutes = () => {}, fetchNotifications = () => {}, _errText = async () => 'x', _netErrText = e => String(e);
        const toggleRoute = async (id, on) => { state.toggled.push([id, on]); return { ok: true }; };
        const fetch = async (url, init) => { state.sent.push([url, Object.fromEntries(init.body)]); return { ok: true, json: async () => ({ ok: true }) }; };
        ${part('async function deleteRoute(', 'async function toggleRoute(')}
        ${part('let _routeMenuCard', 'function _closeRouteMenu(')}
        const _closeRouteMenu = () => {};
        ${part('let _bulkMode', 'function toggleRouteView(')}
        const press = () => {
            const call = /onclick="_closeRouteMenu\\(\\);(deleteRoute\\([^"]*\\))"/.exec(state.menu.innerHTML)[1];
            return eval(call);
        };
        return { _openRouteMenu, toggleBulkSelect, bulkDelete, bulkEnable, press, size: () => _bulkSelected.size };
    `)(state, apps);
    return { state, api };
}

for (const app of apps) {
    const { state, api } = harness();
    const btn = { closest: () => null, getAttribute: n => n === 'data-app' ? JSON.stringify(app) : '', getBoundingClientRect: () => ({ right: 500, bottom: 10, top: 0 }) };
    api._openRouteMenu({ stopPropagation() {} }, btn);
    await api.press();
    const [url, body] = state.sent[0];
    check(url === '/delete/web' && body.enabled === String(app.enabled) && body.protocol === app.protocol && body.configFile === app.configFile && body.agent_id === 'a1', 'the menu of a card names its state and type', state.sent);
}

for (const app of apps) {
    const { state, api } = harness();
    api.toggleBulkSelect('web', app.enabled, app.protocol);
    check(state.cards.map(c => c.box.checked).join() === apps.map(a => a === app).join(), 'one card is selected', state.cards);
    await api.bulkDelete();
    check(state.sent.length === 1 && state.sent[0][1].enabled === String(app.enabled) && state.sent[0][1].protocol === app.protocol && state.sent[0][1].configFile === app.configFile, 'a selected card names its state and type', state.sent);
}

{
    const { state, api } = harness();
    for (const app of apps) api.toggleBulkSelect('web', app.enabled, app.protocol);
    check(api.size() === apps.length, 'every card of one name is its own selection', api.size());
    await api.bulkDelete();
    check(state.sent.map(s => [s[1].protocol, s[1].enabled, s[1].configFile].join(' ')).join() === apps.map(a => [a.protocol, a.enabled, a.configFile].join(' ')).join(), 'each one is deleted', state.sent);
    api.toggleBulkSelect('web', true, 'http');
    api.toggleBulkSelect('web', false, 'tcp');
    await api.bulkEnable();
    check(JSON.stringify(state.toggled) === '[["web",false]]', 'only the disabled one is enabled', state.toggled);
}

const calls = src.match(/fetch\('\/delete\/'/g) || [];
const named = src.match(/data\.append\('enabled', enabled \? 'true' : 'false'\)/g) || [];
check(calls.length === 2 && named.length === calls.length, 'every delete names the state', [calls.length, named.length]);
check((src.match(/data\.append\('protocol', protocol\)/g) || []).length === calls.length, 'every delete names the type');
check((src.match(/onchange="toggleBulkSelect\(\$\{_jsArg\(app\.id\)\},\$\{enabled\},\$\{_jsArg\(proto\)\},\$\{_jsArg\(app\.configFile \|\| ''\)\}\)"/g) || []).length === 2, 'the checkboxes of both views name the state and type');

if (failed) process.exit(1);
console.log('ok');
