import { mkdirSync } from 'node:fs';
import { Chrome } from './chrome.mjs';
import { addAgent, apiPage, NEVER_OPENED, signIn, steps } from './steps.mjs';

const [base, shots] = process.argv.slice(2);
if (!base) {
    console.error('usage: node walk.mjs <address> [folder for pictures]');
    process.exit(2);
}
const EXPECTED = [
    { kind: 'status', text: /^404 .*\/api\/dashboard\/icon\/[a-z0-9-]+$/, why: 'no icon with that name, the next shorter one or the monogram is used' },
    { kind: 'status', text: /^(400|409) .*\/api\/routes\/[^/]+\/raw$/, step: /^raw editor, refused$/, why: 'broken YAML is saved on purpose' },
];
const OPEN = `[...document.querySelectorAll('[id$=Modal],[id$=Panel],[id$=Popout],[id$=Overlay],[id$=Popup],[id$=Menu],[id$=Drawer],[id$=DrawerPanel]')].filter(e => e.id !== 'statsPanel')`;
const all = [];
for (const language of ['en', 'de', 'fa']) {
    for (const theme of ['dark', 'light']) {
        for (const phone of [false, true]) all.push({ language, theme, phone });
    }
}
const only = process.env.TM_WALK ? all.filter(v => process.env.TM_WALK === `${v.language}-${v.theme}-${v.phone ? 'phone' : 'desktop'}`) : all;

const chrome = await Chrome.start();
let failed = 0;
const never = {};

const signIns = [];
let turn = Promise.resolve();
const signInTurn = () => turn = turn.then(async () => {
    const wait = signIns.length < 4 ? 0 : signIns.at(-4) + 62000 - Date.now();
    if (wait > 0) await new Promise(done => setTimeout(done, wait));
    signIns.push(Date.now());
});

async function look({ language, theme, phone }) {
    const name = `${language}-${theme}-${phone ? 'phone' : 'desktop'}`;
    const page = await chrome.page({ base, phone, ...(phone ? { width: 390, height: 844 } : { width: 1400, height: 900 }) });
    const seen = new Set();
    let ids = [], count = 0;
    const note = async () => {
        const [every, open] = await page.js(`const l = ${OPEN}; return [l.map(e => e.id), l.filter(e => { const s = getComputedStyle(e), r = e.getBoundingClientRect(); return s.display !== 'none' && s.visibility !== 'hidden' && r.width > 0 && r.right > 0 && r.left < innerWidth; }).map(e => e.id)]`) || [[], []];
        ids = every;
        open.forEach(id => seen.add(id));
        const wide = await page.js('const s = document.scrollingElement; return s.scrollWidth - s.clientWidth');
        if (wide > 0) page.problem('too wide', `the page scrolls ${wide} px sideways`);
    };
    try {
        await page.send('Page.addScriptToEvaluateOnNewDocument', { source: `for (const [name, of] of [['TM_DEFAULT_THEME', () => '${theme}'], ['TM_LOOK', v => ({ ...v, mode: '${theme}' })]]) { let v = of({}); Object.defineProperty(window, name, { get: () => v, set: x => { v = of(x); } }); } localStorage.setItem('tm-static-setup-v1', '1');` });
        await signInTurn();
        await signIn(page, `/${language}/login`);
        const at = await page.js('return [document.documentElement.lang, document.documentElement.dir, document.documentElement.getAttribute("data-theme")]');
        if (at[0].split('-')[0] !== language || at[1] !== (language === 'fa' ? 'rtl' : 'ltr') || at[2] !== theme) page.problem('wrong page', at.join(' '));
        const agent = await addAgent(page);
        page.step = 'first page';
        await page.goto(`/${language}/`);
        for await (const step of steps(page, agent)) {
            count++;
            await note();
            if (shots) {
                mkdirSync(`${shots}/${name}`, { recursive: true });
                await page.shot(`${shots}/${name}/${String(count).padStart(3, '0')}-${step.replace(/[^a-z0-9]+/gi, '-')}.png`);
            }
        }
        await apiPage(page);
        if (shots) await page.shot(`${shots}/${name}/api.png`);
    } catch (e) {
        page.problem('stopped', e.stack);
    }
    const bad = page.problems.filter(p => !EXPECTED.some(e => e.kind === p.kind && e.text.test(p.text) && (!e.step || e.step.test(p.step))));
    never[name] = ids.filter(id => !seen.has(id) && !NEVER_OPENED[id]);
    console.log(`${bad.length ? 'FAIL' : 'ok  '} ${name}: ${count} steps, ${page.asked.length} requests, ${page.problems.length - bad.length} expected refusals`);
    const said = new Set();
    for (const p of bad) {
        const line = `     ${p.step}: ${p.kind}: ${p.text}`;
        if (!said.has(line)) console.log(line);
        said.add(line);
    }
    failed += bad.length;
    await page.close();
}

const queue = [...only];
await Promise.all(Array.from({ length: Number(process.env.TM_PARALLEL) || 3 }, async () => { while (queue.length) await look(queue.shift()); }));
const names = Object.keys(never);
const closed = names.length ? never[names[0]].filter(id => names.every(n => never[n].includes(id))) : [];
if (closed.length) {
    console.log(`FAIL never opened in any view: ${closed.join(', ')}`);
    failed++;
}
await chrome.stop();
process.exit(failed ? 1 : 0);
