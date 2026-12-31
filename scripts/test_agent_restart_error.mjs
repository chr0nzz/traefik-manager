import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';
import { serverPrelude } from './i18n_test_prelude.mjs';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'static-config.js'), 'utf8');
const grab = (head) => {
    const start = src.indexOf(head);
    if (start < 0) throw new Error(`${head} not found in static-config.js`);
    return src.slice(start, src.indexOf('\n}\n', start) + 2);
};

function makeContext({ agent = { id: 'a1' }, restartError = '', statusOk = true } = {}) {
    const calls = { toasts: [], hidden: 0, banners: 0, reloads: 0, urls: [] };
    const ctx = {
        calls,
        _activeAgent: agent,
        _staticSaved: true,
        setTimeout: (fn, ms) => { if (ms < 8000) Promise.resolve().then(fn); },
        AbortSignal: { timeout: () => undefined },
        encodeURIComponent,
        location: { reload: () => calls.reloads++ },
        document: { getElementById: () => null },
        t: (s, p = {}) => s.replace('{error}', p.error),
        showToast: (msg, kind) => calls.toasts.push([kind, msg]),
        _showRestartOverlay: () => {},
        _hideRestartOverlay: () => calls.hidden++,
        _showStaticRestartBanner: () => calls.banners++,
        _hideStaticRestartBanner: () => {},
        agentFetch: async () => ({ ok: true, status: 200, json: async () => ({ ok: true }) }),
        fetch: async (url) => {
            calls.urls.push(url);
            if (url.endsWith('/static/status')) return { ok: statusOk, json: async () => ({ restart_error: restartError }) };
            return { ok: true, json: async () => ({ ok: true }) };
        },
    };
    vm.createContext(ctx);
    vm.runInContext(serverPrelude(), ctx);
    for (const head of ['async function _agentRestartError(', 'async function _waitForReconnect(', 'async function triggerTraefikRestart(']) {
        vm.runInContext(grab(head), ctx);
    }
    return ctx;
}

let fails = 0;
const check = (label, cond) => {
    console.log(`  ${cond ? 'ok  ' : 'FAIL'} ${label}`);
    if (!cond) fails++;
};

let ctx = makeContext({ restartError: 'container "x" not found' });
await ctx.triggerTraefikRestart();
check('a failed agent restart is shown as an error', ctx.calls.toasts.length === 1 && ctx.calls.toasts[0][0] === 'error' && ctx.calls.toasts[0][1].includes('not found'));
check('and the overlay closes without a reload', ctx.calls.hidden === 1 && ctx.calls.reloads === 0);
check('and the restart is still asked for', ctx.calls.banners === 1 && vm.runInContext('_staticSaved', ctx) === true);

ctx = makeContext({ restartError: 'refused' });
let given = null;
await ctx._waitForReconnect(false, (failed) => { given = failed; });
check('a caller that handles the outcome gets the error', given === 'refused' && ctx.calls.toasts.length === 0);

for (const [label, opts] of [['a successful agent restart', {}], ['an agent without the field', { statusOk: false }], ['the Host', { agent: null }]]) {
    ctx = makeContext(opts);
    await ctx.triggerTraefikRestart();
    check(`${label} reloads as before`, ctx.calls.reloads === 1 && ctx.calls.toasts.length === 0);
}
check('the Host never asks an agent', !ctx.calls.urls.some(u => u.includes('/agents/')));

ctx = makeContext();
given = 'unset';
await ctx._waitForReconnect(false, (failed) => { given = failed; });
check('a caller sees no error when the restart worked', given === undefined);

function noticeContext(agent, reply) {
    const els = {};
    const el = (id) => (els[id] ||= { id, innerHTML: '', style: {}, querySelector: () => null });
    const esc = (s, p = {}) => Object.entries(p).reduce((out, [k, v]) => out.replace(`{${k}}`, v), s);
    const ctx = {
        els, window: {}, console, _activeAgent: agent, _staticSaved: true, _staticMonaco: null, _providerMonaco: null,
        _traefikRuntime: null, _staticRawContent: '', _staticOriginalContent: '', _staticSectionEdits: false,
        _staticPendingChanges: false, _staticLoadedFor: null, _scCounts: {},
        document: { getElementById: el, querySelector: () => null, querySelectorAll: () => [] },
        t: esc, th: esc, tmHtml: (s) => s, _esc: (s) => s, _jsArg: (s) => JSON.stringify(s), _netErrText: (e, f) => f + e,
        encodeURIComponent, requestAnimationFrame: () => {}, _updateStaticTabArrows: () => {},
        _clearStaticPending: () => {}, _hideStaticRestartBanner: () => {}, _scLoadCounts: async () => ({}),
        _buildStaticTabHTML: () => '', initStaticDirtyTracking: () => {}, _renderStaticSections: () => {},
        _renderEpRuntimeWarning: () => {}, _applyStaticSettingsView: () => {}, _scApplyNoteState: () => {},
        fetch: async (url) => ({ ok: true, status: 200, json: async () => url.startsWith('/api/traefik/runtime') ? reply : { raw: '', parsed: {} } }),
        agentFetch: async () => ({ ok: true, json: async () => reply }),
    };
    vm.createContext(ctx);
    vm.runInContext(serverPrelude(), ctx);
    for (const head of ['function _scNotice(', 'function _renderDockerProxyNotice(', 'async function _loadStaticFromDisk(']) {
        vm.runInContext(grab(head), ctx);
    }
    return ctx;
}

const agentReply = { restart_method: 'proxy', traefik_container: 'traefik' };
const hostReply = { method: 'proxy', runtime: 'docker', container: 'traefik' };
for (const [who, agent, base] of [['agent', { id: 'a1' }, agentReply], ['Host', null, hostReply]]) {
    for (const open of [true, false, undefined]) {
        ctx = noticeContext(agent, { ...base, proxy_too_open: open });
        await ctx._loadStaticFromDisk();
        const html = ctx.els.staticProxyNotice ? ctx.els.staticProxyNotice.innerHTML : '';
        check(`${who} notice with proxy_too_open ${open}`, open === true ? html.includes('CONTAINERS=0') && html.includes('ALLOW_RESTARTS=1') : html === '');
    }
}
check('the page has a place for the notice', src.includes('<div id="staticProxyNotice"></div>'));

process.exit(fails ? 1 : 0);
