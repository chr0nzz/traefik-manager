import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'core.js'), 'utf8');
const grab = (head) => {
    const start = src.indexOf(head);
    if (start < 0) throw new Error(`${head} not found in core.js`);
    const end = head.startsWith('const ') ? src.indexOf(';\n', start) + 2 : src.indexOf('\n}\n', start) + 2;
    return src.slice(start, end);
};

const IDS = ['tmConfirmOverlay', 'tmConfirmForm', 'tmConfirmMsg', 'tmConfirmPasswordWrap', 'tmConfirmPassword',
    'tmConfirmOtpWrap', 'tmConfirmOtp', 'tmConfirmReauthWrap', 'tmConfirmReauth', 'tmConfirmErr',
    'tmConfirmOk', 'tmConfirmCancel'];

function response(status, body) {
    return {
        status, ok: status < 400,
        json: async () => body,
        clone() { return response(status, body); },
    };
}

function makeContext(replies) {
    const els = {};
    for (const id of IDS) {
        els[id] = { id, value: '', style: { display: 'none' }, textContent: '', disabled: false, href: '',
                    focused: 0, focus() { this.focused++; } };
    }
    const keyHandlers = new Set();
    const sent = [];
    const queue = [...replies];
    const ctx = {
        els, sent, keyHandlers,
        document: {
            getElementById: (id) => els[id] || null,
            addEventListener: (type, fn) => { if (type === 'keydown') keyHandlers.add(fn); },
            removeEventListener: (type, fn) => { if (type === 'keydown') keyHandlers.delete(fn); },
        },
        setTimeout: (fn) => fn(),
        tmUrl: (p) => '/base' + p,
        t: (s) => s,
        fetch: async (url, init) => {
            sent.push({ url, init, body: init && init.body ? JSON.parse(init.body) : null });
            return queue.shift();
        },
    };
    vm.createContext(ctx);
    for (const head of ['const _TM_CONFIRM_CODES', 'async function _tmConfirmRefusal(',
                        'function _tmAskConfirmation(', 'async function tmConfirmedFetch(']) {
        vm.runInContext(grab(head), ctx);
    }
    return ctx;
}

const tick = () => new Promise(r => setImmediate(r));
const submit = async (ctx) => { await ctx.els.tmConfirmForm.onsubmit({ preventDefault() {} }); await tick(); };

let fails = 0;
const check = (label, cond) => {
    console.log(`  ${cond ? 'ok  ' : 'FAIL'} ${label}`);
    if (!cond) fails++;
};

const PW = { version: 1, required: true, password: true, otp: false, recent_sign_in: false };
const PW_OTP = { ...PW, otp: true };
const OIDC = { ...PW, password: false, recent_sign_in: true };
const refused = (code, confirm, status = 403) => response(status, { ok: false, code, error: `msg ${code}`, confirm });

{
    const ctx = makeContext([response(200, { ok: true })]);
    const res = await ctx.tmConfirmedFetch('/api/agents', { method: 'POST', headers: { 'X-CSRF-Token': 'x' }, body: JSON.stringify({ name: 'a' }) });
    check('no prompt when the server does not ask', res.status === 200 && ctx.els.tmConfirmOverlay.style.display === 'none' && ctx.sent.length === 1);
    check('and the body is sent unchanged', ctx.sent[0].body.name === 'a' && !('confirm_password' in ctx.sent[0].body));
}

{
    const ctx = makeContext([response(403, { ok: false, message: 'csrf' })]);
    const res = await ctx.tmConfirmedFetch('/api/agents', { method: 'POST', body: '{}' });
    check('other refusals are passed through without a prompt', res.status === 403 && ctx.els.tmConfirmOverlay.style.display === 'none');
}

{
    const ctx = makeContext([refused('confirm_required', PW), refused('confirm_invalid', PW), response(200, { ok: true })]);
    const pending = ctx.tmConfirmedFetch('/api/agents/a1', { method: 'DELETE', headers: { 'X-CSRF-Token': 'x' } });
    await tick();
    const els = ctx.els;
    check('the prompt opens for a password', els.tmConfirmOverlay.style.display === 'flex' && els.tmConfirmPasswordWrap.style.display === '');
    check('without a code field when 2FA is off', els.tmConfirmOtpWrap.style.display === 'none');
    check('and shows the server message', els.tmConfirmMsg.textContent === 'msg confirm_required');
    check('and focuses the password', els.tmConfirmPassword.focused === 1);
    els.tmConfirmPassword.value = 'wrong';
    await submit(ctx);
    check('a wrong password keeps the prompt open', els.tmConfirmOverlay.style.display === 'flex');
    check('shows the error', els.tmConfirmErr.style.display === '' && els.tmConfirmErr.textContent === 'msg confirm_invalid');
    check('and clears the password', els.tmConfirmPassword.value === '');
    els.tmConfirmPassword.value = 'right';
    await submit(ctx);
    const res = await pending;
    check('the right password resolves with the answer', res.status === 200);
    check('a DELETE carries the confirmation as JSON', ctx.sent[2].init.method === 'DELETE'
          && ctx.sent[2].init.headers['Content-Type'] === 'application/json'
          && ctx.sent[2].init.headers['X-CSRF-Token'] === 'x'
          && ctx.sent[2].body.confirm_password === 'right' && !('confirm_otp' in ctx.sent[2].body));
    check('the prompt closes and forgets the password', els.tmConfirmOverlay.style.display === 'none' && els.tmConfirmPassword.value === '');
    check('and stops listening for keys', ctx.keyHandlers.size === 0);
}

{
    const ctx = makeContext([refused('confirm_required', PW_OTP), response(200, { ok: true, key: 'k' })]);
    const pending = ctx.tmConfirmedFetch('/api/auth/apikey/generate', { method: 'POST', body: JSON.stringify({ device_name: 'p' }) });
    await tick();
    check('2FA shows the code field', ctx.els.tmConfirmOtpWrap.style.display === '');
    ctx.els.tmConfirmPassword.value = 'pw';
    ctx.els.tmConfirmOtp.value = ' 123456 ';
    await submit(ctx);
    await pending;
    const body = ctx.sent[1].body;
    check('the code and the original fields are sent', body.confirm_otp === '123456' && body.confirm_password === 'pw' && body.device_name === 'p');
    check('the code is cleared', ctx.els.tmConfirmOtp.value === '');
}

{
    const ctx = makeContext([refused('confirm_required', PW), refused('confirm_otp_required', PW_OTP), response(200, { ok: true })]);
    const pending = ctx.tmConfirmedFetch('/api/auth/otp/disable', { method: 'POST' });
    await tick();
    ctx.els.tmConfirmPassword.value = 'pw';
    await submit(ctx);
    check('a code asked for later shows the code field', ctx.els.tmConfirmOtpWrap.style.display === '' && ctx.els.tmConfirmOverlay.style.display === 'flex');
    check('and keeps the password', ctx.els.tmConfirmPassword.value === 'pw');
    ctx.els.tmConfirmOtp.value = '654321';
    await submit(ctx);
    await pending;
    check('then sends both', ctx.sent[2].body.confirm_otp === '654321');
}

{
    const ctx = makeContext([refused('confirm_required', PW), refused('confirm_rate_limited', undefined, 429)]);
    const pending = ctx.tmConfirmedFetch('/api/agents', { method: 'POST', body: '{}' });
    await tick();
    ctx.els.tmConfirmPassword.value = 'pw';
    await submit(ctx);
    check('a rate limit is shown in the prompt', ctx.els.tmConfirmErr.textContent === 'msg confirm_rate_limited' && ctx.els.tmConfirmOverlay.style.display === 'flex');
    ctx.els.tmConfirmCancel.onclick();
    check('cancel resolves with nothing', (await pending) === null);
    check('and clears the fields', ctx.els.tmConfirmPassword.value === '' && ctx.els.tmConfirmOverlay.style.display === 'none');
}

{
    const ctx = makeContext([refused('confirm_required', PW)]);
    const pending = ctx.tmConfirmedFetch('/api/agents', { method: 'POST', body: '{}' });
    await tick();
    await submit(ctx);
    check('an empty password is not sent', ctx.sent.length === 1);
    for (const fn of [...ctx.keyHandlers]) fn({ key: 'Escape' });
    check('Escape cancels', (await pending) === null && ctx.els.tmConfirmOverlay.style.display === 'none');
}

{
    const ctx = makeContext([refused('confirm_required', OIDC)]);
    const pending = ctx.tmConfirmedFetch('/api/agents', { method: 'POST', body: '{}' });
    await tick();
    check('OIDC only: no password field', ctx.els.tmConfirmPasswordWrap.style.display === 'none' && ctx.els.tmConfirmOk.style.display === 'none');
    check('and a sign-in again link under the base path', ctx.els.tmConfirmReauthWrap.style.display === ''
          && ctx.els.tmConfirmReauth.href === '/base/auth/oidc/login?reauth=1');
    ctx.els.tmConfirmCancel.onclick();
    await pending;
}

{
    const ctx = makeContext([refused('confirm_required', { ...PW, recent_sign_in: true })]);
    const pending = ctx.tmConfirmedFetch('/api/agents', { method: 'POST', body: '{}' });
    await tick();
    check('OIDC with local login offers both', ctx.els.tmConfirmPasswordWrap.style.display === '' && ctx.els.tmConfirmReauthWrap.style.display === '');
    ctx.els.tmConfirmCancel.onclick();
    await pending;
}

{
    const ctx = makeContext([refused('confirm_unavailable', { ...PW, password: false })]);
    const pending = ctx.tmConfirmedFetch('/api/agents', { method: 'POST', body: '{}' });
    await tick();
    check('unavailable explains itself without fields', ctx.els.tmConfirmMsg.textContent === 'msg confirm_unavailable'
          && ctx.els.tmConfirmPasswordWrap.style.display === 'none' && ctx.els.tmConfirmReauthWrap.style.display === 'none');
    ctx.els.tmConfirmCancel.onclick();
    check('and closes', (await pending) === null);
}

{
    const ctx = makeContext([refused('confirm_required', PW), refused('confirm_unavailable', PW)]);
    const pending = ctx.tmConfirmedFetch('/api/agents', { method: 'POST', body: '{}' });
    await tick();
    ctx.els.tmConfirmPassword.value = 'pw';
    await submit(ctx);
    const res = await pending;
    check('unavailable after submit hands the answer back', res.status === 403 && ctx.els.tmConfirmOverlay.style.display === 'none');
}

{
    const ctx = makeContext([response(403, { ok: false, code: 'confirm_required', error: '<img src=x onerror=alert(1)>', confirm: PW })]);
    const pending = ctx.tmConfirmedFetch('/api/agents', { method: 'POST', body: '{}' });
    await tick();
    check('server text is set as text, not HTML', ctx.els.tmConfirmMsg.textContent === '<img src=x onerror=alert(1)>' && !('innerHTML' in ctx.els.tmConfirmMsg));
    ctx.els.tmConfirmCancel.onclick();
    await pending;
}

{
    const modal = readFileSync(join(root, 'static', 'js', 'settings-modal.js'), 'utf8');
    const start = modal.indexOf('async function otpToggleFlow(');
    const flow = modal.slice(start, modal.indexOf('\n}\n', start) + 2);
    const setup = (replies) => {
        const ctx = makeContext(replies);
        Object.assign(ctx, { _csrfHeaders: () => ({ 'X-CSRF-Token': 'x' }), toasts: [], showToast: (text) => ctx.toasts.push(text),
                             _errText: async (res) => (await res.json()).error, _netErrText: (e) => String(e), th: (s) => s });
        for (const id of ['otpManualSecret', 'otpQrCanvas', 'otpSetupFlow', 'otpVerifyCode'])
            ctx.els[id] = { style: { display: 'none' }, value: '', textContent: '', appendChild() {}, classList: { remove() {}, add() {} } };
        ctx.document.createElement = () => ({});
        vm.runInContext('let _otpEnabled = false;\n' + flow, ctx);
        return ctx;
    };
    const first = setup([response(200, { secret: 'S1', uri: 'u' })]);
    await first.otpToggleFlow();
    check('the first setup of 2FA asks nothing', first.sent.length === 1 && first.els.tmConfirmOverlay.style.display === 'none' && first.els.otpSetupFlow.style.display === 'flex');

    const again = setup([refused('confirm_required', PW_OTP), response(200, { secret: 'S2', uri: 'u' })]);
    const pending = again.otpToggleFlow();
    await tick();
    check('a setup while 2FA is on opens the prompt', again.els.tmConfirmOverlay.style.display === 'flex' && again.els.tmConfirmOtpWrap.style.display === ''
          && again.els.otpSetupFlow.style.display === 'none' && again.toasts.length === 0);
    again.els.tmConfirmPassword.value = 'pw';
    again.els.tmConfirmOtp.value = '123456';
    await submit(again);
    await pending;
    check('and goes on after it', again.sent[1].url === '/api/auth/otp/setup' && again.sent[1].body.confirm_otp === '123456'
          && again.els.otpManualSecret.textContent === 'S2' && again.els.otpSetupFlow.style.display === 'flex');

    const stopped = setup([refused('confirm_required', PW_OTP)]);
    const left = stopped.otpToggleFlow();
    await tick();
    stopped.els.tmConfirmCancel.onclick();
    await left;
    check('and stops quietly on cancel', stopped.els.otpSetupFlow.style.display === 'none' && stopped.toasts.length === 0 && stopped.sent.length === 1);
}

process.exit(fails ? 1 : 0);
