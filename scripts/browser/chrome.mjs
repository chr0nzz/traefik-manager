import { spawn } from 'node:child_process';
import { mkdtempSync, rmSync, existsSync, readFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const NAMES = ['google-chrome-stable', 'google-chrome', 'chromium', 'chromium-browser'];
export const sleep = ms => new Promise(r => setTimeout(r, ms));

function find() {
    if (process.env.TM_CHROME) return process.env.TM_CHROME;
    for (const dir of (process.env.PATH || '').split(':')) {
        for (const name of NAMES) if (existsSync(join(dir, name))) return join(dir, name);
    }
    throw new Error('no Chrome found, set TM_CHROME');
}

export class Chrome {
    static async start() {
        const c = new Chrome();
        c.profile = mkdtempSync(join(tmpdir().length > 40 ? '/tmp' : tmpdir(), 'tm-chrome-'));
        c.process = spawn(find(), ['--headless=new', '--remote-debugging-port=0', `--user-data-dir=${c.profile}`, '--no-first-run',
            '--disable-background-networking', '--disable-component-update', '--disable-sync', '--no-default-browser-check',
            '--disable-features=Translate,OptimizationHints,MediaRouter', '--no-proxy-server', ...(process.env.CI ? ['--no-sandbox'] : []), 'about:blank'],
        { stdio: 'ignore', env: { ...process.env, TMPDIR: c.profile } });
        process.on('exit', () => c.process.kill('SIGKILL'));
        for (const signal of ['SIGINT', 'SIGTERM', 'SIGHUP']) process.on(signal, () => process.exit(1));
        const file = join(c.profile, 'DevToolsActivePort');
        const written = () => existsSync(file) ? readFileSync(file, 'utf8').split('\n') : [];
        for (const end = Date.now() + 90000; written().length < 2; await sleep(50)) {
            if (c.process.exitCode !== null || c.process.signalCode) throw new Error(`Chrome ended at its start: ${c.process.exitCode ?? c.process.signalCode}`);
            if (Date.now() > end) throw new Error('Chrome did not start within 90 seconds');
        }
        const [port, path] = written();
        c.socket = new WebSocket(`ws://127.0.0.1:${port}${path}`);
        await new Promise((ok, no) => { c.socket.onopen = ok; c.socket.onerror = no; });
        c.last = 0;
        c.waiting = new Map();
        c.pages = new Map();
        c.socket.onmessage = m => {
            const d = JSON.parse(m.data);
            if (d.id) {
                const w = c.waiting.get(d.id);
                c.waiting.delete(d.id);
                if (d.error) w.no(new Error(`${w.method}: ${d.error.message}`));
                else w.ok(d.result);
            } else if (d.sessionId) c.pages.get(d.sessionId)?.event(d.method, d.params);
        };
        return c;
    }

    send(method, params = {}, sessionId) {
        const id = ++this.last;
        return new Promise((ok, no) => {
            this.waiting.set(id, { ok, no, method });
            this.socket.send(JSON.stringify({ id, method, params, sessionId }));
        });
    }

    async page(options) {
        const { browserContextId } = await this.send('Target.createBrowserContext');
        const { targetId } = await this.send('Target.createTarget', { url: 'about:blank', browserContextId });
        const { sessionId } = await this.send('Target.attachToTarget', { targetId, flatten: true });
        const p = new Page(this, sessionId, browserContextId, options);
        this.pages.set(sessionId, p);
        await p.prepare();
        return p;
    }

    async stop() {
        const ended = new Promise(r => this.process.once('exit', r));
        this.send('Browser.close').catch(() => {});
        await Promise.race([ended, sleep(10000)]);
        this.process.kill('SIGKILL');
        this.socket.close();
        for (let i = 0; i < 20; i++) {
            try {
                rmSync(this.profile, { recursive: true, force: true });
                return;
            } catch (e) {
                await sleep(250);
            }
        }
        console.log(`left behind: ${this.profile}`);
    }
}

class Page {
    constructor(chrome, session, context, { base, width = 1400, height = 900, phone = false, withoutPolicy = false }) {
        Object.assign(this, { chrome, session, context, base, width, height, phone, withoutPolicy });
        this.problems = [];
        this.requests = new Map();
        this.asked = [];
        this.step = 'start';
        this.quietSince = Date.now();
    }

    send(method, params) { return this.chrome.send(method, params, this.session); }

    problem(kind, text) { this.problems.push({ step: this.step, kind, text: String(text).slice(0, 400) }); }

    event(method, p) {
        if (method === 'Runtime.exceptionThrown') {
            const d = p.exceptionDetails;
            this.problem('page error', `${d.exception?.description || d.text} ${d.url || ''}:${d.lineNumber}`);
        } else if (method === 'Runtime.consoleAPICalled' && p.type === 'error') {
            const text = p.args.map(a => a.value ?? a.description).join(' ');
            this.problem('console error', /Failed to fetch/.test(text) ? `${this.lost}: ${text}` : text);
        } else if (method === 'Log.entryAdded' && p.entry.level === 'error' && p.entry.source !== 'network') {
            this.problem(p.entry.source === 'security' ? 'policy' : 'log', `${p.entry.text} ${p.entry.url || ''}`);
        } else if (method === 'Network.requestWillBeSent') {
            this.quietSince = Date.now();
            const url = p.request.url;
            if (!/^(data|blob|about):/.test(url)) this.requests.set(p.requestId, Date.now());
            this.asked.push(url);
            if (!url.startsWith(this.base + '/') && !/^(data|blob|about):/.test(url)) this.problem('other host', url);
        } else if (method === 'Network.responseReceived') {
            if (p.response.status >= 400) this.problem('status', `${p.response.status} ${p.response.url}`);
            if (p.type === 'Document' && !p.response.headers['Content-Security-Policy'] && !p.response.headers['content-security-policy']) this.problem('no policy', p.response.url);
        } else if (method === 'Network.loadingFinished' || method === 'Network.loadingFailed') {
            this.requests.delete(p.requestId);
            this.quietSince = Date.now();
            if (p.errorText) this.lost = `${p.errorText}${p.canceled ? ' (canceled)' : ''}`;
            if (p.blockedReason) this.problem('blocked', p.blockedReason);
        } else if (method === 'Runtime.bindingCalled') {
            this.problem(p.name === 'tmPolicy' ? 'policy' : 'script ran', p.payload);
        } else if (method === 'Page.loadEventFired') {
            this.loaded?.();
        } else if (method === 'Page.javascriptDialogOpening') {
            this.problem('dialog', p.message);
            this.send('Page.handleJavaScriptDialog', { accept: true });
        }
    }

    async prepare() {
        for (const domain of ['Page', 'Runtime', 'Log', 'Network']) await this.send(`${domain}.enable`);
        await this.send('Runtime.addBinding', { name: 'tmPolicy' });
        await this.send('Runtime.addBinding', { name: 'pwned' });
        await this.send('Page.addScriptToEvaluateOnNewDocument', { source:
            "document.addEventListener('securitypolicyviolation', e => tmPolicy(e.violatedDirective + ' ' + e.blockedURI + ' ' + e.sourceFile + ':' + e.lineNumber));" });
        if (this.withoutPolicy) await this.send('Page.setBypassCSP', { enabled: true });
        await this.send('Emulation.setDeviceMetricsOverride', { width: this.width, height: this.height, deviceScaleFactor: 1, mobile: this.phone });
        if (this.phone) await this.send('Emulation.setTouchEmulationEnabled', { enabled: true });
    }

    pending() { return [...this.requests.values()].filter(at => Date.now() - at < 2500).length; }

    async goto(path) {
        this.requests.clear();
        const loaded = new Promise(r => { this.loaded = r; });
        await this.send('Page.navigate', { url: this.base + path });
        if (!await Promise.race([loaded.then(() => true), sleep(20000)])) this.problem('slow', `${path} did not load`);
        await this.settle();
    }

    async js(code) {
        const run = this.send('Runtime.evaluate', { expression: `(async () => { ${code} })()`, awaitPromise: true, returnByValue: true, userGesture: true });
        run.catch(() => {});
        const r = await Promise.race([run, sleep(20000).then(() => null)]);
        if (!r) {
            this.problem('step failed', `no end after 20 s: ${code.slice(0, 120)}`);
            return undefined;
        }
        if (r.exceptionDetails) {
            this.problem('step failed', r.exceptionDetails.exception?.description || r.exceptionDetails.text);
            return undefined;
        }
        return r.result.value;
    }

    async settle(quiet = 150, most = 5000) {
        const end = Date.now() + most;
        await sleep(60);
        while (Date.now() < end && (this.pending() || Date.now() - this.quietSince < quiet)) await sleep(40);
    }

    async until(code, most = 10000) {
        const end = Date.now() + most;
        while (Date.now() < end) {
            if (await this.js(`return !!(${code})`)) return true;
            await sleep(80);
        }
        this.problem('never', code);
        return false;
    }

    async shot(file) {
        const { writeFileSync } = await import('node:fs');
        await this.js('for (const a of document.getAnimations()) { if (a.effect.getComputedTiming().endTime === Infinity) { a.pause(); a.currentTime = 0; } else a.finish(); }');
        await sleep(120);
        const { data } = await this.send('Page.captureScreenshot', { format: 'png' });
        writeFileSync(file, Buffer.from(data, 'base64'));
        await this.js("for (const a of document.getAnimations()) if (a.playState === 'paused') a.play();");
    }

    async close() { await this.chrome.send('Target.disposeBrowserContext', { browserContextId: this.context }); }
}
