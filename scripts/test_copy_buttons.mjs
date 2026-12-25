import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const read = f => readFileSync(join(root, 'static', 'js', f), 'utf8');
const core = read('core.js'), routes = read('routes.js');
const fn = (src, head) => { const i = src.indexOf(head); if (i < 0) throw new Error(head + ' is gone'); return src.slice(i, src.indexOf('\n}\n', i) + 3); };

let fails = 0;
const ok = (cond, what) => { console.log(`  ${cond ? 'ok  ' : 'FAIL'} ${what}`); if (!cond) fails++; };

function page(clipboard, commandWorks) {
    const seen = { copied: [], toasts: [], areas: 0 };
    const ctx = {
        navigator: clipboard === null ? {} : { clipboard: { writeText: async v => { if (!clipboard) throw new Error('denied'); seen.copied.push(v); } } },
        document: {
            createElement: () => ({ style: {}, select() { seen.selected = this.value; }, remove() { seen.areas--; } }),
            body: { appendChild() { seen.areas++; } },
            execCommand: () => { if (commandWorks) seen.copied.push(seen.selected); return commandWorks; },
            getElementById: () => ({ style: {} }),
        },
        setTimeout: () => 0, clearTimeout() {}, t: s => s, tc: (c, s) => s, thc: (c, s) => s, th: s => s,
        showToast: m => seen.toasts.push(m), _esc: s => s.replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;').replace(/'/g, '&#39;'),
    };
    vm.createContext(ctx);
    vm.runInContext(['function _writeClipboard(', 'function _copyFailed(', 'function _copyCode(', 'function _emptyMountState(', 'function _jsArg('].map(h => fn(core, h)).join('') + fn(routes, 'function _copyToClipboard('), ctx);
    return { ctx, seen };
}

const code = '- "/path/to it\'s":/app/acme.json:ro\n# <second> line & more';
for (const [name, clipboard, command, copied, toast] of [
    ['with HTTPS', true, false, true, 0], ['without HTTPS', null, true, true, 0], ['without HTTPS, refused', null, false, false, 1], ['refused by the browser', false, false, false, 1]]) {
    for (const how of ['_copyCode', '_copyToClipboard']) {
        const p = page(clipboard, command);
        const btn = { style: {}, innerHTML: 'Copy' };
        p.ctx.btn = btn; p.ctx.code = code;
        vm.runInContext(how === '_copyCode' ? '_copyCode(btn, code)' : '_copyToClipboard(code)', p.ctx);
        await new Promise(r => setImmediate(r));
        ok((p.seen.copied[0] === code) === copied && p.seen.toasts.length === toast && (!toast || p.seen.toasts[0].startsWith(clipboard === null ? 'Copying needs HTTPS' : 'Could not copy')) && p.seen.areas === 0, `${how} ${name}`);
    }
}
{
    const p = page(true);
    p.ctx.step = { html: 'x', code };
    const html = vm.runInContext("_emptyMountState({ icon: 'i', title: 't', description: 'd', steps: [step], note: '' })", p.ctx);
    const handler = html.match(/<button onclick="([^"]*)"/)[1].replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&lt;/g, '<').replace(/&amp;/g, '&');
    vm.runInContext(`(function () { ${handler} }).call({ style: {} })`, p.ctx);
    await new Promise(r => setImmediate(r));
    ok(p.seen.copied[0] === code, 'the button of the "not mounted" hint copies its text');
}
if (fails) process.exit(1);
