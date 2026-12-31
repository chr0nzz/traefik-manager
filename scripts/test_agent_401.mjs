import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';
import { serverPrelude } from './i18n_test_prelude.mjs';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const core = readFileSync(join(root, 'static', 'js', 'core.js'), 'utf8');
const crowdsec = readFileSync(join(root, 'static', 'js', 'crowdsec.js'), 'utf8');
const between = (src, from, to) => {
    const start = src.indexOf(from), end = src.indexOf(to, start);
    if (start < 0 || end < 0) throw new Error(`${from} not found`);
    return src.slice(start, end + to.length);
};

function response(status, body) {
    return {
        status, ok: status < 400, clone: () => response(status, body),
        json: async () => { if (body === undefined) throw new Error('not JSON'); return body; },
        text: async () => (body === undefined ? '<html>' : JSON.stringify(body)), headers: { get: () => null },
    };
}

async function run(url, status, body, call) {
    const els = {};
    const location = { origin: 'http://tm', pathname: '/', search: '', href: '' };
    const ctx = {
        URL, location, toasts: [], cleared: 0, setTimeout: () => {}, TM_BASE: '',
        document: { getElementById: (id) => (els[id] ??= { value: '198.51.100.7', textContent: '', style: {} }), querySelector: () => null },
        t: (s, v) => s.replace(/\{(\w+)\}/g, (m, k) => (v && k in v ? v[k] : m)), tc: (c, s) => s, tabCacheClear: () => { ctx.cleared++; },
        _csrfHeaders: () => ({}), _netErrText: (e, f) => f, _confirm: async () => true, showToast: (text, kind) => ctx.toasts.push([kind, text]),
        closeCsBanModal: () => {}, refreshCrowdSecTab: () => {}, _csBanType: 'ban', _TM_CONFIRM_CODES: [], _TM_REFUSAL_CODES: [],
    };
    ctx.window = ctx;
    ctx.fetch = async () => response(status, body);
    vm.createContext(ctx);
    vm.runInContext(serverPrelude() + `let _csPaintedKey = 'here'; const _tabCacheKey = () => 'here';`, ctx);
    vm.runInContext(between(core, 'let _tmAuthLost = false;', '\n})();\n'), ctx);
    vm.runInContext('const _ERR_TEXT_MAX = 600;\n' + between(core, 'async function _serverText(', '\n}\n') + between(core, 'async function _errText(', '\n}\n'), ctx);
    vm.runInContext(between(crowdsec, 'async function submitCsBan(', '\n}\n') + between(crowdsec, 'async function csUnban(', '\n}\n'), ctx);
    ctx.agentFetch = (path, init) => ctx.fetch('/api/agents/proxy/a1' + path.slice(4), init);
    const out = call ? await call(ctx) : await ctx.fetch(url);
    return { ctx, els, out, left: location.href, text: call ? '' : await ctx._errText(out, 'fallback') };
}

let fails = 0;
const check = (label, cond) => {
    console.log(`  ${cond ? 'ok  ' : 'FAIL'} ${label}`);
    if (!cond) fails++;
};

const PROXY = '/api/agents/proxy/a1/crowdsec/decisions';
const lost = { ok: false, error: 'Not authenticated', auth_required: true };
const lapi = { ok: false, error: 'failed to add decision: access forbidden', code: 'decision_add_failed' };
{
    const r = await run(PROXY, 401, lapi);
    check('a 401 an agent passed on keeps the user signed in', r.left === '' && r.ctx.cleared === 0);
    check('and its text is shown', r.text === lapi.error);
    check('the caller still gets the answer', r.out.status === 401);
}
{
    const r = await run(PROXY, 401, { ok: false, error: 'The agent refused the API key', code: 'unauthorized' });
    check('a refused agent key keeps the user signed in', r.left === '' && r.text === 'The agent refused the API key');
}
for (const [name, url, body] of [['the agent proxy', PROXY, lost], ['the Host', '/api/routes', lost], ['the Host without the flag', '/api/routes', { error: 'x' }],
                                 ['a sign-in in front of TM', PROXY, undefined], ['a sign-in in front of TM with JSON', '/api/routes', undefined]]) {
    const r = await run(url, 401, body);
    check(`a lost session on ${name} goes to the sign-in page`, r.left.startsWith('/login?next='));
    check(`with its text on ${name}`, r.text === (body === undefined || body === lost ? 'Session expired. Sign in again.' : 'x') && r.ctx.cleared <= 1);
}
{
    const r = await run('', 401, lapi, (ctx) => ctx.submitCsBan());
    check('adding a ban shows the reason', r.left === '' && r.els.csBanErrorMsg.textContent === lapi.error);
    const d = await run('', 401, { message: 'access forbidden' }, (ctx) => ctx.csUnban(5));
    check('removing a ban shows the reason', d.left === '' && d.ctx.toasts.length === 1 && d.ctx.toasts[0][1] === 'access forbidden');
    for (const [name, body, kind] of [['the Host', { ok: true }, 'success'], ['an agent', { nbDeleted: '1', ok: true }, 'success'], ['an agent before 2.0', { nbDeleted: '1' }, 'success'],
                                      ['a refusal with 200', { ok: false, error: 'no' }, 'error'], ['an answer that is not JSON', undefined, 'error']]) {
        const u = await run('', 200, body, (ctx) => ctx.csUnban(5));
        check(`removing a ban, ${name}: ${kind}`, u.ctx.toasts.length === 1 && u.ctx.toasts[0][0] === kind);
    }
}

process.exit(fails ? 1 : 0);
