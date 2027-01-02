import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const grab = (file, head, end = '\n}\n') => {
    const src = readFileSync(join(root, 'static', 'js', file), 'utf8');
    const start = src.indexOf(head);
    if (start < 0) throw new Error(`${head} not found in ${file}`);
    return src.slice(start, src.indexOf(end, start) + end.length);
};
let fails = 0;
const check = (ok, label, got) => { if (!ok) { fails++; console.error('FAIL', label, JSON.stringify(got)); } };

const els = {};
['sigRuntime', 'entrypointsBar', 'logStats', 'logsContent', 'logSearch', 'statsPanel'].forEach(id => { els[id] = { innerHTML: 'host', value: 'host', style: {}, scrollTop: 0, querySelectorAll: () => [] }; });
let card = true, answer, painted = 0;
const c = vm.createContext({
    window: {}, console, Date, JSON, Set, document: { getElementById: id => els[id] || null, querySelector: q => (q.includes('sig-pq-card') && card ? { remove() { card = false; } } : null) },
    _activeAgent: null, _agentHealthInfo: {}, sessionStorage: { getItem: () => JSON.stringify({ overview: null, lines: ['old'] }), setItem: (k, v) => { stored.push([k, v]); } },
    _rhMap: {}, _rhMeta: {}, _sdApiStatusMap: null, _sdModel: null, _sdScope: null, _sdSkeletonHtml: 'skeleton', _sdApplyPayloads: () => { painted++; },
    _allLogLines: ['host line'], _logParsed: [1], _lgLoadError: '', _lgStamp: 5, _logCountryFilter: 'DE', _logFacet: { pq: 'classic', router: 'web@file' }, _currentLogLines: 100, LG_CACHE_LINES: 10,
    _geoEnabled: false, _geoAvailable: false, _tabCacheHydrated: new Set(), TAB_CACHE_PREFIX: 'x.', loadGeoStatus: async () => {}, _lgBind() {}, renderLogs() { painted++; }, _lgPqLoad() {}, _lgAutoSync() {}, _lgHydrate() { painted++; }, _lgScrollEl: () => null,
    parseLogLine: () => null, th: s => s, thc: (_c, s) => s, t: s => s, _esc: String, _errText: async () => 'error', _netErrText: () => 'lost', _emptyMountState: () => 'not mounted', tmHtml: s => s,
    agentFetch: () => new Promise((ok, no) => { answer = { ok, no }; }),
});
const stored = [];
for (const [file, head, end] of [['core.js', 'function _serverNow('], ['core.js', 'function _serverOffline('], ['core.js', 'function _tabCacheKey('], ['core.js', 'function tabCacheGet('], ['core.js', 'function tabCachePut('], ['core.js', 'function tabCacheHydrate('],
    ['dashboard.js', 'function _sdShowSkeleton('], ['dashboard.js', 'window._sdServerChanged = function', '\n};\n'], ['logs.js', 'window._lgServerChanged = function', '\n};\n'], ['logs.js', 'async function refreshLogs(']]) vm.runInContext(grab(file, head, end), c);
const settle = () => new Promise(done => setTimeout(done, 5));

c.window._sdServerChanged();
check(els.entrypointsBar.innerHTML === '' && els.sigRuntime.innerHTML === '' && !card && els.statsPanel.innerHTML === 'skeleton', 'entry points, post-quantum card and runtime of the old server are gone', [els.entrypointsBar, els.sigRuntime, card]);
check(painted === 1, 'a server that was seen before shows its own last numbers', painted);
c._activeAgent = { id: 'dead' };
c._agentHealthInfo.dead = { ok: false };
c.window._sdServerChanged();
check(painted === 1, 'a server that is offline shows none', painted);

c._activeAgent = null;
c.window._lgServerChanged();
check(els.logsContent.innerHTML === '' && els.logStats.innerHTML === '' && els.logSearch.value === '' && c._allLogLines.length === 0 && c._logFacet.router === '' && c._logCountryFilter === '', 'log lines and filters are gone', [c._allLogLines, c._logFacet]);
c._tabCacheHydrated.add('x.0.host.logs');
for (const [what, finish] of [['an answer', () => answer.ok({ ok: true, json: async () => ({ lines: ['host line'] }) })], ['an error', () => answer.ok({ ok: false })], ['a missing log', () => answer.ok({ ok: true, json: async () => ({ error: 'x' }) })], ['a lost connection', () => answer.no(new Error('x'))]]) {
    c._activeAgent = null;
    const loading = c.refreshLogs();
    c._activeAgent = { id: 'a1' };
    c.window._lgServerChanged();
    const was = painted;
    finish();
    await loading;
    await settle();
    check(c._allLogLines.length === 0 && painted === was && els.logsContent.innerHTML === '' && stored.length === 0, `${what} of the old server that comes late is dropped`, [c._allLogLines, els.logsContent.innerHTML, stored]);
}
c._activeAgent = null;
const loading = c.refreshLogs();
answer.ok({ ok: true, json: async () => ({ lines: ['a', 'b'] }) });
await loading;
check(c._allLogLines.length === 2 && stored.length === 1, 'without a switch the lines are shown', c._allLogLines);

if (fails) process.exit(1);
console.log('server switch: all checks passed');
