import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import { serverPrelude } from './i18n_test_prelude.mjs';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'middlewares.js'), 'utf8');
const from = src.indexOf('async function deleteMw(');
const to = src.indexOf('function _tmMwIcon(', from);
if (from < 0 || to < 0) {
    console.error('deleteMw moved');
    process.exit(1);
}

const posted = [];
const fetch = async (url, options) => {
    posted.push(options.body);
    return posted.length === 1
        ? { status: 409, ok: false, json: async () => ({ ok: false, inUseBy: ['db'] }) }
        : { status: 200, ok: true, json: async () => ({ ok: true }) };
};
const text = s => s;
const run = new Function('fetch', '_confirm', '_confirmWordFor', 't', 'tn', 'tc', 'tmList', '_activeAgent', 'document',
    'showToast', 'refreshRoutes', 'fetchNotifications', 'window', '_cachedMiddlewares',
    serverPrelude() + src.slice(from, to) + '\nreturn deleteMw;')(
    fetch, async () => true, () => '', text, text, (c, s) => s, a => a.join(', '), null, { querySelector: () => null },
    () => {}, () => {}, () => {}, {}, null);

await run('auth', 'dynamic.yml', 'tcp');
console.log(JSON.stringify({
    sent: posted.map(b => b.get('mwProtocol')),
    forced: posted.map(b => b.get('force')),
    cards: src.split("deleteMw(${_jsArg(mw.name)}").slice(1).filter(s => /^\$\{(mwCfArg|cfArg)\},\$\{_jsArg\(mw\.type \|\| 'http'\)\}\)/.test(s)).length,
}));
