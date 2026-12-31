import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import { serverPrelude } from './i18n_test_prelude.mjs';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'static-config.js'), 'utf8');
const start = src.indexOf('let _staticRestartNeeded = false;');
const end = src.indexOf('let _routeYamlMonaco', start);
if (start < 0 || end < 0) {
    console.error('could not find the static save code in static/js/static-config.js');
    process.exit(1);
}

const bar = { style: {}, className: '', innerHTML: '' };
const state = { reply: { ok: true } };
const api = new Function('bar', 'state', `
    ${serverPrelude()}
    let _activeAgent = null, _staticPendingChanges = false, _staticSaved = false, _staticSectionEdits = false;
    let _staticMonaco = null, _staticRawContent = 'x', _staticOriginalContent = '';
    const document = { getElementById: () => bar };
    const th = s => s, t = s => s, thc = (c, s) => s, tmHtml = s => s;
    const _esc = s => String(s).replace(/</g, '&lt;');
    const showToast = () => {}, _renderStaticSections = () => {}, _loadStaticFromDisk = async () => {};
    const _csrfHeaders = () => ({}), _errText = async () => '', _netErrText = (e, s) => { throw e; };
    const send = async () => { if (state.during) state.during(); return { ok: true, json: async () => state.reply }; };
    const fetch = send, agentFetch = send;
    ${src.slice(start, end)}
    return {
        server: id => { _activeAgent = id ? { id } : null; _renderStaticStateBar(); },
        save: saveStaticConfig, hide: _hideStaticRestartBanner,
    };
`)(bar, state);

let failed = 0;
function check(label, ok) {
    if (ok) return;
    failed++;
    console.error('FAIL ' + label + ': ' + bar.innerHTML);
}
const shown = text => bar.innerHTML.includes(text);

state.reply = { ok: true, warnings: ['host <clash'] };
await api.save();
check('host warning is shown and escaped', shown('host &lt;clash'));
api.server('a1');
check('host warning is not shown for an agent', !shown('clash'));
api.server('');
check('host warning is back on the host', shown('host &lt;clash'));

api.server('a1');
state.reply = { ok: true, warnings: ['agent clash'] };
await api.save();
check('agent warning is shown', shown('agent clash') && !shown('host'));
state.reply = { ok: true };
await api.save();
check('a clean save clears the warning', !shown('clash'));

api.server('');
api.hide();
state.reply = { ok: true };
api.server('a1');
await api.save();
api.server('');
check('a hidden bar does not bring its warning back', !shown('clash'));

state.reply = { ok: true, warnings: ['late clash'] };
state.during = () => { state.during = null; api.server('a1'); };
await api.save();
check('a save that finishes after switching server is not shown there', !shown('late clash'));

process.exit(failed ? 1 : 0);
