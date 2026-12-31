import { readFileSync } from 'node:fs';
import { i18nPrelude, serverPrelude } from './i18n_test_prelude.mjs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'certs.js'), 'utf8');
const start = src.indexOf('async function _tlsDefaultQuestion(');
const end = src.indexOf('\n}\n', src.indexOf('async function deleteTlsOption(')) + 3;
if (start < 0 || end < start) {
    console.error('could not find the TLS profile functions in static/js/certs.js');
    process.exit(1);
}

let failed = 0;
function check(ok, label, got) {
    if (ok) return;
    failed++;
    console.error('FAIL ' + label + (got === undefined ? '' : ': ' + JSON.stringify(got)));
}

function harness(answers, agree) {
    const state = { asked: [], sent: [], toasts: [], answers: [...answers], agree };
    const api = new Function('state', `
        ${i18nPrelude()}
        ${serverPrelude()}
        const fields = { tlsOptName: 'strict', tlsOptEditName: 'default' };
        const document = {
            querySelector: () => ({ content: 'tok' }),
            getElementById: id => id === 'tlsOptConfigFileSelect' ? null : { value: fields[id] || '', checked: false },
        };
        const _activeAgent = { id: 'a1' };
        const _tlsSrv = () => 'a1';
        const confirm = msg => { state.asked.push({ first: msg }); return true; };
        const _confirm = async (msg, title, label) => { state.asked.push({ msg, title, label }); return state.agree; };
        const showToast = (msg, kind) => state.toasts.push([kind || 'success', msg]);
        const _errText = async res => (await res.json()).message, _netErrText = e => 'network ' + e;
        const closeTlsOptionModal = () => {}, refreshTlsOptionsTab = () => {}, _dropTlsOptionsCache = () => {}, _populateTlsOptionsSelect = () => {};
        const reply = a => ({ ok: a.status === 200, status: a.status, json: async () => a.body, clone: () => reply(a) });
        const fetch = async (url, init) => { state.sent.push({ url, method: init.method, body: init.body ? JSON.parse(init.body) : null }); return reply(state.answers.shift()); };
        ${src.slice(start, end)}
        return { saveTlsOption, deleteTlsOption };
    `)(state);
    return { state, api };
}

const ask = { status: 409, body: { ok: false, needsConfirm: true, message: 'These routes use default: a, b. Without it, they no longer ask for a client certificate' } };
const used = { status: 409, body: { ok: false, message: 'strict is still used by a', inUseBy: ['a'] } };
const done = { status: 200, body: { ok: true } };

let h = harness([ask, done], true);
await h.api.deleteTlsOption('default', 'x.yml');
check(h.state.sent.length === 2 && !h.state.sent[0].url.includes('force') && h.state.sent[1].url.includes('force=true'), 'a confirmed delete is sent again with force', h.state.sent);
check(h.state.sent[1].url.includes('server=a1') && h.state.sent[1].url.includes('configFile=x.yml'), 'the second delete names the same server and file', h.state.sent);
check(h.state.asked.length === 2 && h.state.asked[1].msg.includes('a, b') && h.state.toasts[0][0] === 'success', 'the routes are shown', h.state);

h = harness([ask], false);
await h.api.deleteTlsOption('default', '');
check(h.state.sent.length === 1 && !h.state.toasts.length, 'a cancelled delete sends nothing more', h.state);

h = harness([used], true);
await h.api.deleteTlsOption('strict', '');
check(h.state.sent.length === 1 && h.state.asked.length === 1 && h.state.toasts[0][0] === 'error', 'a profile in use is only reported', h.state);

h = harness([ask, ask], true);
await h.api.deleteTlsOption('default', '');
check(h.state.sent.length === 2 && h.state.toasts[0][0] === 'error', 'a second refusal does not loop', h.state);

h = harness([ask, done], true);
await h.api.saveTlsOption();
check(h.state.sent.length === 2 && !('force' in h.state.sent[0].body) && h.state.sent[1].body.force === true && h.state.sent[1].body.originalName === 'default', 'a confirmed rename is sent again with force', h.state.sent);

h = harness([ask], false);
await h.api.saveTlsOption();
check(h.state.sent.length === 1 && !h.state.toasts.length, 'a cancelled rename sends nothing more', h.state);

if (failed) process.exit(1);
console.log('ok');
