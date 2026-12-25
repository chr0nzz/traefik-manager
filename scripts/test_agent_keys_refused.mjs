import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const read = (name) => readFileSync(join(root, 'static', 'js', name), 'utf8');
const core = read('core.js');
const modal = read('settings-modal.js');
const grab = (src, head) => {
    const start = src.indexOf(head);
    if (start < 0) throw new Error(`${head} not found`);
    const end = head.startsWith('const ') ? src.indexOf(';\n', start) + 2 : src.indexOf('\n}\n', start) + 2;
    return src.slice(start, end);
};

function response(status, body) {
    return { status, ok: status < 400, json: async () => body, text: async () => JSON.stringify(body), clone() { return response(status, body); } };
}

const TEXT = 'Only the main key of this agent (TMA_API_KEY) can create or delete API keys. This request used an extra key.';
const refused = () => response(403, { ok: false, error: TEXT, code: 'main_key_required' });

function makeContext(reply) {
    const els = {};
    const ctx = {
        els, toasts: [], sent: [], asked: 0,
        document: { getElementById: (id) => (els[id] ??= { value: 'phone', textContent: '', innerHTML: '', disabled: false, style: {}, focus() {} }) },
        fetch: async (url, init) => { ctx.sent.push(init.method || 'GET'); return reply(); },
        t: (s) => s, tc: (c, s) => s, th: (s) => s, thc: (c, s) => s,
        _esc: (s) => String(s), _jsArg: (s) => JSON.stringify(s), tmDate: (s) => s,
        _csrfHeaders: () => ({}), _netErrText: (e, f) => `${f}: ${e.message}`, tabCacheClear: () => {},
        showToast: (text, kind) => ctx.toasts.push([kind, text]), _confirm: async () => true,
        _tmAskConfirmation: () => { ctx.asked++; return null; },
        _tmNewToken: '', _keysAgentId: 'a1', _activeAgent: { id: 'a1', name: 'edge' },
        loadAgentKeys: () => {}, loadActiveAgentKeys: () => {},
    };
    vm.createContext(ctx);
    for (const head of ['const _TM_CONFIRM_CODES', 'const _TM_REFUSAL_CODES', 'const _ERR_TEXT_MAX', 'async function _serverText(', 'async function _errText(', 'async function _tmConfirmRefusal(',
                        'async function tmConfirmedFetch(']) vm.runInContext(grab(core, head), ctx);
    for (const head of ['async function createAgentKey(', 'async function deleteAgentKey(', 'async function createActiveAgentKey(',
                        'async function deleteActiveAgentKey(']) vm.runInContext(grab(modal, head), ctx);
    return ctx;
}

let fails = 0;
const check = (label, cond) => {
    console.log(`  ${cond ? 'ok  ' : 'FAIL'} ${label}`);
    if (!cond) fails++;
};

for (const [name, err, btn] of [['createAgentKey', 'agentKeyCreateErr', 'agentKeyCreateBtn'],
                                ['createActiveAgentKey', 'activeAgentKeyCreateErr', 'activeAgentKeyCreateBtn']]) {
    const ctx = makeContext(refused);
    await ctx[name]();
    check(`${name}: the reason is shown`, ctx.els[err].textContent === TEXT && ctx.els[err].style.display === '');
    check(`${name}: the button works again`, ctx.els[btn].disabled === false && ctx.els[btn].textContent === 'Create');
    check(`${name}: no second password prompt`, ctx.asked === 0 && ctx.sent.length === 1);
}
for (const [name, args] of [['deleteAgentKey', ['a1', 'k1', 'phone']], ['deleteActiveAgentKey', ['k1', 'phone']]]) {
    const ctx = makeContext(refused);
    await ctx[name](...args);
    check(`${name}: the reason is shown once`, ctx.toasts.length === 1 && ctx.toasts[0][0] === 'error' && ctx.toasts[0][1] === TEXT);
}
{
    const ctx = makeContext(refused);
    check('another 403 keeps its text', (await ctx._errText(response(403, { error: 'x', code: 'csrf' }), 'f')) === 'Not allowed. Your session may have expired.');
    check('a 403 without JSON keeps its text', (await ctx._errText({ status: 403, clone: () => ({ json: async () => { throw new Error('no'); } }) }, 'f'))
          === 'Not allowed. Your session may have expired.');
    check('an unreadable key file is named', (await ctx._errText(response(503, { error: 'cannot read', code: 'keys_unreadable' }), 'f')) === 'cannot read');
}

process.exit(fails ? 1 : 0);
