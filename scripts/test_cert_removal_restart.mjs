import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'certs.js'), 'utf8');
const start = src.indexOf('async function _sendCertRemoval(');
const fn = src.slice(start, src.indexOf('\n}\n', start) + 2);

async function run(body, failed, ok = true) {
    const seen = { toasts: [], refreshed: 0, hidden: 0, waits: [] };
    const fill = (s, p = {}) => Object.entries(p).reduce((out, [k, v]) => out.replace(`{${k}}`, v), s);
    const ctx = {
        t: fill, tn: (one, many, n, p = {}) => fill(n === 1 ? one : many, { n, ...p }),
        showToast: (msg, kind) => seen.toasts.push([kind || 'success', msg]),
        refreshCertsTab: () => seen.refreshed++,
        _showRestartOverlay: () => {}, _hideRestartOverlay: () => seen.hidden++,
        _csrfHeaders: () => ({}), _netErrText: (e, f) => f,
        _waitForReconnect: async (immediate, done) => { seen.waits.push(immediate); done(failed); },
        fetch: async () => ({ ok, status: ok ? 200 : 500, json: async () => body }),
    };
    vm.createContext(ctx);
    vm.runInContext(fn, ctx);
    await ctx._sendCertRemoval([{ resolver: 'le', main: 'a.example.com' }], 'a1');
    return seen;
}

let fails = 0;
const check = (label, cond) => {
    console.log(`  ${cond ? 'ok  ' : 'FAIL'} ${label}`);
    if (!cond) fails++;
};

let s = await run({ ok: true, removed: 2, restarted: true }, undefined);
check('a restart that worked reports the removal only', s.toasts.length === 1 && s.toasts[0][0] === 'success' && s.toasts[0][1].includes('Removed 2') && s.refreshed === 1);

s = await run({ ok: true, removed: 2, restarted: true }, 'container gone');
check('a restart that failed is an error naming the cause', s.toasts.length === 1 && s.toasts[0][0] === 'error' && s.toasts[0][1].includes('container gone') && s.toasts[0][1].includes('Removed 2'));
check('and it refreshes and closes the overlay', s.refreshed === 1 && s.hidden === 1);

s = await run({ ok: false, partial: true, restarted: true, error: 'stopped at b.json' }, undefined, false);
check('a partial removal with a restart that worked shows its own error', s.toasts.length === 1 && s.toasts[0][1] === 'stopped at b.json' && s.refreshed === 1);

s = await run({ ok: false, partial: true, restarted: true, error: 'stopped at b.json' }, 'container gone', false);
check('a partial removal also shows a failed restart', s.toasts.length === 2 && s.toasts[1][0] === 'error' && s.toasts[1][1].includes('container gone') && s.refreshed === 1);

process.exit(fails ? 1 : 0);
