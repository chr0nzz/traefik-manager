import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';
import { i18nPrelude } from './i18n_test_prelude.mjs';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const read = f => readFileSync(join(root, 'static', 'js', f), 'utf8');
const core = read('core.js'), routes = read('routes.js'), modal = read('settings-modal.js'), stat = read('static-config.js'), map = read('routemap.js'), certs = read('certs.js');
const fn = (src, head) => {
    const at = src.indexOf(head);
    if (at < 0) throw new Error('moved: ' + head);
    return src.slice(at, src.indexOf(head.startsWith('const ') || head.startsWith('let ') ? ';\n' : '\n}\n', at) + 2) + '\n';
};

const HOSTILE = '<img src=x onerror=alert(1)>"\'';
let fails = 0;
const ok = (label, cond, detail = '') => {
    console.log(`  ${cond ? 'ok  ' : 'FAIL'} ${label}${cond ? '' : '  -> ' + detail}`);
    if (!cond) fails++;
};

const answer = (status, body, type = 'application/json') => new Response(typeof body === 'string' ? body : JSON.stringify(body), { status, headers: { 'Content-Type': type } });

function page(replies) {
    const els = {}, seen = { toasts: [], asked: [], sent: [], reloads: 0, markers: [] };
    const el = id => (els[id] ??= { id, style: {}, innerHTML: '', textContent: '', value: '', dataset: {}, classList: { add() {}, remove() {}, toggle() {} } });
    const ctx = vm.createContext({
        console, URL, Response, FormData, JSON, String, Number, Promise, Array, Object, seen, els,
        setTimeout: f => { f(); return 0; }, encodeURIComponent,
        document: { getElementById: el, querySelector: () => ({ content: 'tok' }) },
        location: { origin: 'http://tm', pathname: '/', search: '', reload: () => seen.reloads++ },
    });
    ctx.window = ctx;
    ctx.fetch = async (url, init) => { seen.sent.push([url, init]); const r = replies.length > 1 ? replies.shift() : replies[0]; return typeof r === 'function' ? r(url) : r.clone(); };
    vm.runInContext(i18nPrelude() + `
        let _activeAgent = null, _bulkSelected = new Map(), _routeYamlMonaco = null, _routeYamlId = 'r', _routeYamlFingerprints = {}, _routeYamlContent = 'x: 1', _rmConfig = {};
        const TM_BASE = '';
        const agentFetch = fetchLater, _gitFetch = fetchLater;
        function fetchLater(u, i) { return window.fetch(u, i); }
        function _csrfHeaders() { return { 'X-CSRF-Token': 'tok' }; }
        function tabCacheClear() {}
        function showToast(m, k) { seen.toasts.push([k, m]); }
        function fetchNotifications() {} function loadGitStatus() {} function loadGitCommits() {} function closeSettingsModal() {} function refreshRoutes() {}
        function refreshStorageBanner() { seen.banner = 'asked again'; }
        function loadOverviewStats() {} function renderRouteGrid() {} function renderMwGrid() {} function _syncPopoutOpen() {}
        async function _confirm() { return true; }
        async function _confirmWith(o) { seen.asked.push(o); return { ok: seen.answers ? seen.answers.shift() : true, checked: false }; }
        async function _sharedOk() { return true; }
        function _routeCertOption() { return Promise.resolve(null); } function _confirmWordFor() { return ''; } function _routeNameList() { return ''; }
        function _bulkCard(id) { return cards[id] || null; } function _bulkApp(id) { return apps[id] || null; }
        const cards = { r1: { dataset: { protocol: 'tcp', configfile: 'a.yml' } } }, apps = { r2: { protocol: 'udp', configFile: 'b.yml' }, r1: { protocol: 'http' } };
        function _rmServerId() { return ''; }
        function toggleBulkMode() {} function clearBulkSelect() {} function _updateBulkBar() {} function exitBulkMode() {}
        ` + ['const _TM_CONFIRM_CODES', 'const _TM_REFUSAL_CODES', 'const _ERR_TEXT_MAX', 'async function _serverText(', 'async function _errText(', 'function _netErrText(',
             'function _esc(', 'function _jsArg(', 'function _toastTime(', 'async function _sayRefused('].map(h => fn(core, h)).join('')
        + core.slice(core.indexOf('let _tmAuthLost = false;'), core.indexOf('\n})();\n', core.indexOf('let _tmAuthLost = false;')) + 7).replace(/const TM_BASE = .*\n/, '')
        + ['function _clearRouteViews(', 'function _configErrorRows(', 'function _renderConfigErrorBanner(', 'async function bulkDelete('].map(h => fn(routes, h)).join('')
        + ['function _gitByAgent(', 'function _gitLeftOut(', 'async function gitPushNow(', 'async function gitRestoreCommit(', 'async function testOidcProvider(', 'async function loadOidcStatus(', 'async function saveOidcConfig(', 'async function oidcToggleEnabled('].map(h => fn(modal, h)).join('')
        + ['function _notice(', 'function _showRouteYamlRefusal(', 'async function _routeYamlRefused(', 'async function _postRouteYaml(', 'async function saveRouteYaml(',
           'function _routeYamlQuery(', 'async function openRouteYamlEditor(', 'function closeRouteYamlEditor('].map(h => fn(stat, h)).join('')
        + 'let _certFileErrors = [];' + fn(certs, 'function _certFileNotice(')
        + fn(map, 'let _rmSaveQueue') + fn(map, 'const _rmSaves ') + fn(map, 'function _rmSavesOf(') + fn(map, 'function rmSaveConfig(') + fn(map, 'async function _rmSaveChange('), ctx);
    return { ctx, seen, el, run: code => vm.runInContext(`(async () => ${code})()`, ctx) };
}

console.log('the text of the server is shown as it is');
for (const status of [400, 404, 409, 429, 500, 502, 503]) {
    for (const key of ['error', 'message']) {
        const p = page([answer(status, { ok: false, [key]: 'dynamic.yml, line 4: ' + HOSTILE })]);
        ok(`${status} with ${key}`, await p.run("_errText(await fetch('/api/x', { method: 'GET' }), 'Failed')") === 'dynamic.yml, line 4: ' + HOSTILE);
    }
}
{
    const p = page([answer(404, '<html>', 'text/html')]);
    ok('404 without a text', await p.run("_errText(await fetch('/x'), 'Failed')") === 'Failed (not found)');
    const q = page([answer(503, 'Traefik Manager is starting', 'text/plain; charset=utf-8')]);
    ok('503 as plain text', await q.run("_errText(await fetch('/x'), 'Failed')") === 'Traefik Manager is starting');
    ok('a long text stays longer', p.ctx._toastTime !== undefined && await p.run("_toastTime('x'.repeat(200))") === 12000 && await p.run("_toastTime('x')") === 4000);
}

console.log('every code of the agent and of the raw editor');
{
    const codes = ['messages.json', 'raw.json'].flatMap(f => Object.entries(JSON.parse(readFileSync(join(root, 'internal', 'agenterrors', f), 'utf8'))));
    const p = page([answer(200, {})]);
    for (const [code, { id }] of codes) {
        const text = id.replace(/%\(\w+\)[sd]/g, 'dynamic-config-file-name.yml');
        const params = { file: 'a.yml', line: 3 };
        p.ctx.fetchNext = answer(409, { ok: false, error: text, code, params });
        const said = await p.run('_errText(fetchNext, "Failed")');
        await p.run('_routeYamlRefused(fetchNext)');
        if (said !== text || !p.el('routeYamlRefusal').innerHTML.endsWith(await p.run(`_esc(${JSON.stringify(text)})`))) ok(code, false, said);
    }
    ok(`${codes.length} texts, whole and unchanged`, codes.length > 100);
}

console.log('another change is being saved');
const BUSY = { ok: false, error: 'Another change is being saved', code: 'edit_busy' };
{
    const p = page([answer(503, BUSY), answer(503, BUSY), answer(200, { ok: true })]);
    const res = await p.run("fetch('/save', { method: 'POST', body: 'a=1' })");
    ok('asked, sent again until saved', res.status === 200 && p.seen.asked.length === 2 && p.seen.sent.length === 3 && p.seen.sent[2][1].body === 'a=1', JSON.stringify(p.seen.asked));
    ok('the text of the server is in the question', p.seen.asked[0].message === BUSY.error && p.seen.asked[0].okLabel === 'Try again');
}
{
    const p = page([answer(503, BUSY)]);
    p.seen.answers = [false];
    const res = await p.run("fetch('/save', { method: 'POST' })");
    ok('no: the caller gets the refusal', res.status === 503 && p.seen.sent.length === 1 && (await res.json()).error === BUSY.error);
    const g = page([answer(503, BUSY)]);
    await g.run("fetch('/api/x')");
    ok('a read is not asked about', g.seen.asked.length === 0);
    const o = page([answer(503, { ok: false, error: 'CrowdSec is not configured' })]);
    await o.run("fetch('/api/x', { method: 'POST' })");
    ok('another 503 is not asked about', o.seen.asked.length === 0 && o.seen.sent.length === 1);
}

console.log('settings that cannot be read');
{
    const p = page([answer(503, { ok: false, error: 'manager.yml, line 3: ' + HOSTILE, code: 'settings_unreadable' }), answer(200, {})]);
    await p.run("fetch('/api/routes')");
    const box = p.el('storageBanner');
    ok('a notice with the reason', box.style.display === 'block' && box.innerHTML.includes('manager.yml, line 3') && !box.innerHTML.includes('<img'), box.innerHTML);
    await p.run("fetch('/api/health')");
    ok('stays while only the health check answers', p.seen.banner === undefined);
    await p.run("fetch('/api/routes')");
    ok('goes when the settings are back', p.seen.banner === 'asked again');
}

console.log('files that are not shown');
{
    const p = page([answer(200, {})]);
    await p.run(`_renderConfigErrorBanner([{ file: ${JSON.stringify(HOSTILE)}, error: ${JSON.stringify('link of another user ' + HOSTILE)} }, { file: '', error: 'only a text' }])`);
    const html = p.el('configErrorBanner').innerHTML;
    ok('name and reason, escaped', html.includes('link of another user') && html.includes('only a text') && !html.includes('<img') && !html.includes('undefined'), html);
    const notice = await p.run(`(_certFileErrors = [{ file: ${JSON.stringify(HOSTILE)}, error: ${JSON.stringify('line 4 ' + HOSTILE)} }], _certFileNotice())`);
    ok('the Certs tab names the file and the reason, escaped', notice.includes('line 4') && !notice.includes('<img'), notice);
    ok('the Certs tab says nothing without a broken file', await p.run('(_certFileErrors = [], _certFileNotice())') === '');
    await p.run("_clearRouteViews('Agent timed out.')");
    ok('a failed load says why', p.el('configErrorBanner').innerHTML.includes('Showing nothing for this server: Agent timed out. Nothing below'), p.el('configErrorBanner').innerHTML);
}

console.log('git');
{
    const p = page([answer(200, { ok: true, skipped: ['acme.yml'], warning: 'Not pushed: acme.yml is a certificate store' })]);
    await p.run('gitPushNow()');
    ok('push: what was left out', p.seen.asked.length === 1 && p.seen.asked[0].notes[0] === 'Not pushed: acme.yml is a certificate store' && p.seen.asked[0].notice === true);
    const a = page([answer(200, { ok: true, unreadable: [{ name: 'a.yml', error: 'Could not read a.yml' }] })]);
    await a.run("(_activeAgent = { id: 'a1' }, gitPushNow())");
    ok('push of an agent: files it cannot read', a.seen.asked[0]?.notes[0] === 'Could not read a.yml');
    const n = page([answer(200, { ok: true })]);
    await n.run('gitPushNow()');
    ok('push: nothing left out, no dialog', n.seen.asked.length === 0 && n.seen.toasts[0][1] === 'Pushed successfully');
    const r = page([answer(200, { ok: true, skipped: ['old.yml'], warning: 'x.yml is not valid YAML\nThese files were not restored: old.yml' })]);
    await r.run("gitRestoreCommit('abc', 'abc')");
    ok('restore: every warning on its own line, then the page reloads', r.seen.asked[0]?.notes.length === 2 && r.seen.reloads === 1, JSON.stringify(r.seen));
    const e = page([answer(200, { ok: true, skipped: ['old.yml'], warning: 'English of the agent' })]);
    await e.run("(_activeAgent = { id: 'a1' }, gitRestoreCommit('abc', 'abc'))");
    ok('restore of an agent: a text of the page', e.seen.asked[0]?.notes[0].endsWith('empty: old.yml'));
}

console.log('bulk delete');
{
    const p = page([answer(200, { ok: true })]);
    await p.run("(_bulkSelected = new Map([['on r1', { id: 'r1', enabled: true }], ['off r2', { id: 'r2', enabled: false }]]), bulkDelete())").catch(() => {});
    const sent = p.seen.sent.filter(s => String(s[0]).startsWith('/delete/')).map(s => [s[1].body.get('protocol'), s[1].body.get('enabled')].join());
    ok('sends the protocol and the state of each route', JSON.stringify(sent) === '["tcp,true","udp,false"]', JSON.stringify(sent));
}

console.log('raw editor');
{
    const refusal = { ok: false, code: 'raw_file_broken', error: `${HOSTILE}.yml cannot be edited here. Line 7: bad`, params: { file: 'a.yml', line: 7 } };
    const p = page([answer(409, refusal)]);
    await p.run('saveRouteYaml()');
    const box = p.el('routeYamlRefusal');
    ok('409 stays in the dialog, escaped', box.style.display === 'block' && box.innerHTML.includes('Line 7: bad') && !box.innerHTML.includes('<img') && p.seen.toasts.length === 1, box.innerHTML);
    await p.run('closeRouteYamlEditor()');
    ok('gone when the dialog closes', box.style.display === 'none' && box.innerHTML === '');
    const q = page([answer(400, { ok: false, error: 'Line 2: tabs', params: { line: 2 } })]);
    q.ctx.monaco = { MarkerSeverity: { Error: 8 }, editor: { setModelMarkers: (m, o, list) => q.seen.markers.push(list) } };
    await q.run("(_routeYamlMonaco = { getValue: () => 'a', revealLineInCenter: n => { seen.line = n; }, getModel: () => ({ getLineCount: () => 5, getLineMaxColumn: () => 9 }) }, saveRouteYaml())");
    ok('a line of the text is marked', q.seen.line === 2 && q.seen.markers.at(-1)[0].startLineNumber === 2, JSON.stringify(q.seen.markers));
    const g = page([answer(409, refusal)]);
    await g.run("openRouteYamlEditor('a')");
    ok('a route that cannot be opened says why until it is read', g.seen.asked[0]?.message === refusal.error && g.el('routeYamlPopout').style.display !== 'flex');
}

console.log('OIDC box for unencrypted addresses');
for (const [stored, ticked] of [[{ oidc_allow_http: true }, true], [{}, false]]) {
    const p = page([answer(200, stored)]);
    p.el('oidcAllowHttp').checked = !ticked;
    await p.run('loadOidcStatus()');
    ok(`the page shows ${ticked ? 'on' : 'off'}`, p.el('oidcAllowHttp').checked === ticked);
}
for (const ticked of [true, false]) {
    for (const [call, key] of [['testOidcProvider()', 'allow_http'], ['saveOidcConfig()', 'oidc_allow_http'], ['oidcToggleEnabled()', 'oidc_allow_http']]) {
        const p = page([answer(200, { ok: false, error: 'x' })]);
        p.ctx.tmConfirmedFetch = p.ctx.fetch;
        p.el('oidcProviderUrl').value = 'https://id.test';
        p.el('oidcAllowHttp').checked = ticked;
        await p.run(call);
        ok(`${call} sends ${ticked}`, JSON.parse(p.seen.sent[0][1].body)[key] === ticked, JSON.stringify(p.seen.sent[0]));
    }
}

console.log('OIDC test');
for (const [body, color, parts] of [
    [{ ok: true, issuer: 'https://id.test' }, 'var(--green)', ['https://id.test']],
    [{ ok: false, error: 'names http addresses ' + HOSTILE }, 'var(--red)', ['names http addresses ' + HOSTILE]],
]) {
    const p = page([answer(200, body)]);
    p.el('oidcProviderUrl').value = 'https://id.test';
    await p.run('testOidcProvider()');
    const shown = p.el('oidcTestResult');
    ok(body.ok ? 'reachable' : 'an error', shown.style.color === color && parts.every(x => shown.textContent.includes(x)) && shown.innerHTML === '', shown.textContent);
}

console.log('dashboard settings');
{
    const p = page([answer(200, {}), answer(409, { ok: false, error: 'dashboard.yml cannot be kept' })]);
    ok('a refused save says why', await p.run('rmSaveConfig(() => {})') === false && p.seen.toasts[0][1] === 'dashboard.yml cannot be kept');
}

console.log(fails ? `\n${fails} check(s) failed` : '\nall checks passed');
process.exit(fails ? 1 : 0);
