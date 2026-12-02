import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'settings-modal.js'), 'utf8');
const grab = (head) => {
    const start = src.indexOf(head);
    if (start < 0) throw new Error(`${head} not found in settings-modal.js`);
    return src.slice(start, src.indexOf('\n}\n', start) + 2);
};

function makeContext(values) {
    const els = {};
    const el = (id) => (els[id] ||= { value: '', style: {}, textContent: '', disabled: false });
    Object.entries(values).forEach(([id, v]) => { el(id).value = v; });
    const sent = [];
    const ctx = {
        els, sent, _agentWizId: 'a1', _agEditOrig: { name: 'alpha', url: 'http://a1:8090' },
        document: { getElementById: el }, t: (s) => s, tc: (_c, s) => s,
        _csrfHeaders: () => ({}), _errText: async (_r, f) => f, _netErrText: (_e, f) => f, refreshAgentRegistry: () => {},
        fetch: async (_url, opts) => { sent.push(JSON.parse(opts.body)); return { ok: true, json: async () => ({ ok: true }) }; },
    };
    vm.createContext(ctx);
    for (const head of ['function _agentUrlChanged(', 'function _agentIdentityChanged(', 'async function saveAgentIdentity(']) {
        vm.runInContext(grab(head), ctx);
    }
    return ctx;
}

let fails = 0;
const check = (label, cond) => {
    console.log(`  ${cond ? 'ok  ' : 'FAIL'} ${label}`);
    if (!cond) fails++;
};

for (const url of ['http://a1:8090', 'http://a1:8090/', ' http://a1:8090// ']) {
    const ctx = makeContext({ agEditName: 'renamed', agEditUrl: url, agEditKey: 'left-over' });
    ctx._agentIdentityChanged();
    check(`the key field stays hidden for ${JSON.stringify(url)}`, ctx.els.agEditKeyFld.style.display === 'none' && ctx.els.agEditSaveBtn.disabled === false);
    await ctx.saveAgentIdentity();
    check('and the key is not sent', ctx.sent.length === 1 && !('current_api_key' in ctx.sent[0]) && ctx.sent[0].name === 'renamed');
}

let ctx = makeContext({ agEditName: 'alpha', agEditUrl: 'https://new:8090' });
ctx._agentIdentityChanged();
check('a new URL shows the key field and waits for the key', ctx.els.agEditKeyFld.style.display === '' && ctx.els.agEditSaveBtn.disabled === true);
ctx.els.agEditKey.value = ' the-key ';
ctx._agentIdentityChanged();
check('and can be saved with one', ctx.els.agEditSaveBtn.disabled === false);
await ctx.saveAgentIdentity();
check('the key is sent with a new URL', ctx.sent[0].current_api_key === 'the-key' && ctx.sent[0].url === 'https://new:8090');
check('and cleared and hidden afterwards', ctx.els.agEditKey.value === '' && ctx.els.agEditKeyFld.style.display === 'none');

process.exit(fails ? 1 : 0);
