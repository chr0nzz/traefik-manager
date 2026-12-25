import { spawn } from 'node:child_process';
import { createSign, generateKeyPairSync } from 'node:crypto';
import { createServer } from 'node:http';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { Chrome, sleep } from './chrome.mjs';

const [program, root] = process.argv.slice(2);
if (!root) {
    console.error('usage: node again.mjs <program> <folder with static and locale>');
    process.exit(2);
}
const work = mkdtempSync(join(tmpdir(), 'tm-again-'));
const { privateKey, publicKey } = generateKeyPairSync('rsa', { modulusLength: 2048 });
const b64 = v => Buffer.from(typeof v === 'string' ? v : JSON.stringify(v)).toString('base64url');
const listen = (server, host) => new Promise(r => server.listen(0, host, () => r(server.address().port)));

let issuer = '', behind = 0, approvals = 0;
const provider = createServer((req, res) => {
    const url = new URL(req.url, issuer);
    const json = v => { res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify(v)); };
    if (url.pathname === '/.well-known/openid-configuration') {
        return json({ issuer, authorization_endpoint: `${issuer}/authorize`, token_endpoint: `${issuer}/token`, jwks_uri: `${issuer}/keys`, id_token_signing_alg_values_supported: ['RS256'] });
    }
    if (url.pathname === '/keys') return json({ keys: [{ ...publicKey.export({ format: 'jwk' }), kid: 'k', use: 'sig', alg: 'RS256' }] });
    if (url.pathname === '/authorize') {
        res.setHeader('Content-Type', 'text/html');
        res.setHeader('Cross-Origin-Opener-Policy', 'same-origin');
        const back = `${url.searchParams.get('redirect_uri')}?state=${url.searchParams.get('state')}&code=${url.searchParams.get('nonce')}`;
        return res.end(`<title>provider</title><a id="yes" href="${back.replaceAll('&', '&amp;')}">Sign in</a>`);
    }
    let body = '';
    req.on('data', d => { body += d; });
    req.on('end', () => {
        approvals++;
        const now = Math.floor(Date.now() / 1000);
        const head = `${b64({ alg: 'RS256', kid: 'k' })}.${b64({ iss: issuer, aud: 'tm', sub: 'u', email: 'a@b.test', email_verified: true, nonce: new URLSearchParams(body).get('code'), iat: now, exp: now + 300, auth_time: now - behind })}`;
        json({ access_token: 'x', token_type: 'Bearer', id_token: `${head}.${createSign('RSA-SHA256').update(head).sign(privateKey).toString('base64url')}` });
    });
});
const slow = createServer((req, res) => setTimeout(() => { res.setHeader('Content-Type', 'application/json'); res.end('{}'); }, req.url.startsWith('/api/overview') ? 1500 : 0));
issuer = `http://127.0.0.2:${await listen(provider, '127.0.0.2')}`;
const traefik = `http://127.0.0.1:${await listen(slow, '127.0.0.1')}`;

mkdirSync(join(work, 'dynamic'));
writeFileSync(join(work, 'manager.yml'), JSON.stringify({ setup_complete: true, auth_enabled: false, otp_enabled: false, traefik_api_url: traefik, domains: ['example.test'],
    oidc_enabled: true, oidc_provider_url: issuer, oidc_client_id: 'tm', oidc_client_secret: 's', oidc_allowed_emails: 'a@b.test' }), { mode: 0o600 });
const free = createServer(), port = await listen(free, '127.0.0.1');
await new Promise(r => free.close(r));
const base = `http://localhost:${port}`;
let log = '';
const app = spawn(program, [], { cwd: root, stdio: ['ignore', 'pipe', 'pipe'], env: { PATH: process.env.PATH, HOME: work, TM_APP_DIR: root, GUNICORN_BIND: `127.0.0.1:${port}`, COOKIE_SECURE: 'false',
    SETTINGS_PATH: join(work, 'manager.yml'), CONFIG_DIR: join(work, 'dynamic'), BACKUP_DIR: join(work, 'backups'), SECRET_KEY: 'browser-test-secret-0123456789abcdef' } });
for (const s of [app.stdout, app.stderr]) s.on('data', d => { log += d; });
process.on('exit', () => app.kill('SIGKILL'));
for (let i = 0; i < 100 && !log.includes('UP and Ready'); i++) await sleep(100);

let failed = 0;
const check = (what, good, detail = '') => {
    console.log(`${good ? 'ok  ' : 'FAIL'} sign in again: ${what}${good ? '' : `  ${detail}`}`);
    if (!good) failed++;
};
const chrome = await Chrome.start();
const page = await chrome.page({ base });
const windows = async () => (await chrome.send('Target.getTargets')).targetInfos.filter(t => t.type === 'page' && t.browserContextId === page.context && t.targetId !== page.target);
page.target = (await chrome.send('Target.getTargets')).targetInfos.find(t => t.type === 'page' && t.browserContextId === page.context).targetId;
async function within(id, code) {
    const { sessionId } = await chrome.send('Target.attachToTarget', { targetId: id, flatten: true });
    const r = await chrome.send('Runtime.evaluate', { expression: code, returnByValue: true, userGesture: true }, sessionId).catch(() => ({ result: {} }));
    await chrome.send('Target.detachFromTarget', { sessionId }).catch(() => {});
    return r.result.value;
}
async function eventually(test, most = 12000) {
    for (const end = Date.now() + most; Date.now() < end; await sleep(100)) {
        const v = await test();
        if (v) return v;
    }
    return null;
}
const providerWindow = () => eventually(async () => (await windows()).find(t => t.url.startsWith(issuer)));
const approve = async () => {
    const w = await providerWindow();
    if (w) await eventually(() => within(w.targetId, "const a = document.getElementById('yes'); a ? (a.click(), true) : false"));
    return w;
};
const shown = id => page.js(`const e = document.getElementById(${JSON.stringify(id)}); return !!e && e.getClientRects().length > 0`);
async function ask(name) {
    await page.js(`await openSettingsModal('auth'); document.getElementById('auth-tab-apikeys').click(); showAddApiKeyForm(); document.getElementById('apikeyDeviceName').value = ${JSON.stringify(name)}; window.still = true; generateApiKey();`);
    return eventually(() => shown('tmConfirmReauth'));
}
const keys = async () => (await page.js("return (await (await fetch('/api/auth/apikey/status')).json()).keys")).map(k => k.name);

try {
    await page.goto('/auth/oidc/login');
    await page.js("document.getElementById('yes').click()");
    await page.until("typeof switchTab === 'function' && document.readyState === 'complete'", 20000);
    await page.settle();

    check('the question is shown', await ask('phone one'));
    const save = "return (await fetch('/api/settings/tabs', { method: 'POST', headers: { 'Content-Type': 'application/json', ..._csrfHeaders() }, body: '{}' })).status";
    const free = () => page.js("window.went = false; fetch('/api/auth/apikey/status').then(() => { window.went = true; }); await new Promise(r => setTimeout(r, 1500)); return window.went");
    const went = () => eventually(() => page.js('return window.went === true'), 4000);
    const focused = v => page.js(`document.hasFocus = () => ${v}`);
    await focused(false);
    await page.js("document.getElementById('tmConfirmReauth').click()");
    const left = await providerWindow();
    await sleep(1200);
    check('requests wait while the window is open', left && !await free());
    await page.js("for (const name of ['tm-signed-in-again', 'tm-sign-in:/other']) new BroadcastChannel(name).postMessage({ token: 'foreign', again: true })");
    check('a message of another instance ends nothing', !await free() && await shown('tmConfirmReauth'));
    await chrome.send('Target.closeTarget', { targetId: left.targetId });
    await focused(true);
    check('a closed window lets the page go on', await went() && await free() && await shown('tmConfirmReauth'));
    check('and saving works', await page.js(save) !== 403);
    await focused(false);
    await page.js("window.slow = fetch('/api/traefik/overview').then(r => r.status); document.getElementById('tmConfirmReauth').click();");
    check('the provider opens in a window of its own', await approve());
    check('the window closes', await eventually(async () => (await windows()).length === 0), JSON.stringify(await windows()));
    check('the key is made and shown', await eventually(() => shown('apikeyDisplay')) && (await keys()).join() === 'phone one', log.slice(-900));
    if (process.env.TM_SHOTS) {
        mkdirSync(process.env.TM_SHOTS, { recursive: true });
        await page.shot(join(process.env.TM_SHOTS, 'again.png'));
    }
    check('the page was never left', await page.js('return window.still === true') && !await shown('tmConfirmReauth'));
    check('later changes work with the new session', await page.js(save) !== 403);

    await sleep(100);
    behind = 9000;
    await page.goto('/auth/oidc/login');
    await page.js("document.getElementById('yes').click()");
    await page.until("typeof switchTab === 'function' && document.readyState === 'complete'", 20000);
    check('a normal sign-in still confirms nothing', await ask('phone two'));
    await focused(false);
    await page.js("document.getElementById('tmConfirmReauth').click()");
    await approve();
    const refused = await eventually(async () => (await windows()).find(t => t.url.startsWith(base)));
    check('a refused sign-in stays open and says why', refused && await eventually(() => within(refused.targetId, "document.body.innerText.includes('did not ask you to sign in again')")));
    check('and makes no key', await shown('tmConfirmReauth'));
    check('and lets the page go on without a click', await free() && await page.js(save) !== 403);
    await page.js("document.getElementById('tmConfirmCancel').click()");
    check('cancel lets the page go on', (await keys()).join() === 'phone one');
    behind = 0;
    if (refused) {
        await within(refused.targetId, "document.querySelector('a[href$=\"/auth/oidc/login\"]').click()");
        await approve();
        await eventually(() => within(refused.targetId, "document.readyState === 'complete' && typeof switchTab === 'function'"));
        check('a sign-in that is finished later leaves saving as it was', await page.js(save) !== 403);
        await chrome.send('Target.closeTarget', { targetId: refused.targetId });
    }

    check('asked once more', await ask('phone three'));
    await page.js("window.open = () => null; document.getElementById('tmConfirmReauth').click();");
    await page.until("document.getElementById('yes')");
    await page.js("document.getElementById('yes').click()");
    await page.until("typeof switchTab === 'function' && document.readyState === 'complete'", 20000);
    check('without a window it goes through the page itself', await page.js("return location.pathname + location.search") === '/');
    const broken = page.problems.filter(p => ['page error', 'policy', 'step failed', 'never'].includes(p.kind));
    check('no script error', broken.length === 0, JSON.stringify(broken));
} finally {
    await chrome.stop();
    app.kill('SIGTERM');
    await new Promise(r => { app.on('exit', r); setTimeout(r, 3000); });
    provider.closeAllConnections();
    slow.closeAllConnections();
    provider.close();
    slow.close();
    rmSync(work, { recursive: true, force: true });
}
console.log(failed ? `${failed} failed` : `all fine, ${approvals} sign-ins`);
process.exit(failed ? 1 : 0);
