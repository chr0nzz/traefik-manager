import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const grab = (file, head) => {
    const src = readFileSync(join(root, 'static', 'js', file), 'utf8');
    const start = src.indexOf(head);
    if (start < 0) throw new Error(`${head} not found in ${file}`);
    return src.slice(start, src.indexOf('\n}\n', start) + 2);
};

const els = {};
const el = (id) => (els[id] ||= { innerHTML: '', style: {} });
const sent = [];
const ctx = {
    document: { getElementById: el, querySelector: () => ({ content: 't' }) },
    t: (s) => s, tc: (_c, s) => s, th: (s) => s, thc: (_c, s) => s,
    _confirm: async () => true, showToast: () => {}, loadApiKeyStatus: () => {},
    _errText: async (_r, f) => f, _netErrText: (_e, f) => f,
    fetch: async (_url, opts) => { sent.push(JSON.parse(opts.body)); return { ok: true, json: async () => ({ ok: true }) }; },
};
vm.createContext(ctx);
for (const [file, head] of [['core.js', 'function _esc('], ['core.js', 'function _jsArg('],
    ['settings.js', 'function _renderApiKeyList('], ['settings.js', 'async function revokeApiKey(']]) {
    vm.runInContext(grab(file, head), ctx);
}

let fails = 0;
const check = (label, cond) => {
    console.log(`  ${cond ? 'ok  ' : 'FAIL'} ${label}`);
    if (!cond) fails++;
};

ctx._renderApiKeyList([{ id: 'kabc123def456', name: '<img src=x>', preview: 'abcd<b>...wxyz' }]);
const html = el('apikeyList').innerHTML;
check('the name and preview are escaped', !html.includes('<img') && !html.includes('<b>'));
const call = /onclick="revokeApiKey\(([^)]*)\)"/.exec(html);
check('the button passes the id', call && call[1].includes('kabc123def456'));

await ctx.revokeApiKey('kabc123def456', 'abcd...wxyz');
check('revoke sends the id only', sent.length === 1 && sent[0].id === 'kabc123def456' && !('preview' in sent[0]));

await ctx.revokeApiKey('', 'abcd...wxyz');
check('a server without ids still gets the preview', sent[1].preview === 'abcd...wxyz' && !('id' in sent[1]));

process.exit(fails ? 1 : 0);
