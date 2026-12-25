import { Chrome } from './chrome.mjs';
import { addAgent, signIn, steps } from './steps.mjs';

const [base, shots] = process.argv.slice(2);
if (!base) {
    console.error('usage: node hostile.mjs <address> [folder for pictures]');
    process.exit(2);
}
const LOOK = `const out = [];
document.querySelectorAll('tm-pwned, [data-pwned], img[src="x"], svg[onload], a[href^="javascript:" i]').forEach(e => out.push('markup: ' + e.outerHTML.slice(0, 160)));
document.querySelectorAll('*').forEach(e => { for (const a of e.attributes) {
    if (!/^on/i.test(a.name) || !a.value.includes('pwned')) continue;
    if (a.value.replace(/"(?:[^"\\\\]|\\\\.)*"/g, '').includes('pwned')) out.push('handler: ' + a.value.slice(0, 200));
    else try { new Function(a.value); } catch (x) { out.push('broken handler: ' + a.value.slice(0, 200)); }
} });
return [out, document.body.innerText.includes('pwned') || document.body.innerHTML.includes('pwned')];`;

const chrome = await Chrome.start();
let failed = 0;
for (const withoutPolicy of [true, false]) {
    const name = withoutPolicy ? 'policy off' : 'policy on';
    const page = await chrome.page({ base, withoutPolicy });
    let count = 0, met = 0;
    try {
        await page.send('Page.addScriptToEvaluateOnNewDocument', { source: `localStorage.setItem('tm-static-setup-v1', '1');
            window.agentName = 'edge<img src=x onerror=pwned("agent")>\\'"'; window.badFile = 'dynamic/x" data-pwned="1" onmouseover="pwned(1)<img src=x onerror=pwned(1)>.yml';` });
        await signIn(page);
        const agent = await addAgent(page);
        page.step = 'first page';
        await page.goto('/');
        for await (const step of steps(page, agent)) {
            count++;
            const [found, there] = await page.js(LOOK) || [[], false];
            if (there) met++;
            for (const f of new Set(found)) page.problem('got through', f);
            if (shots && found.length) await page.shot(`${shots}/hostile-${count}.png`);
        }
        page.step = 'error text of the server';
        for (const text of ['<img src=x onerror=pwned(1)><tm-pwned>', '" data-pwned="1', "');pwned(1);//"]) {
            await page.js(`const real = window.fetch; const said = ${JSON.stringify(text)};
                window.fetch = async () => new Response(JSON.stringify({ ok: false, error: said, message: said, code: 'x', params: { line: 1 }, warning: said, skipped: [said] }), { status: 409, headers: { 'Content-Type': 'application/json' } });
                try { _notice(said, said, [said]); showToast(said, 'error', false); _showLockedNotice(said); _showRouteYamlRefusal({ error: said }); _renderConfigErrorBanner([{ file: said, error: said }]);
                    await refreshRoutes(); await refreshCertsTab(); await loadGitCommits(); await gitPushNow(); await loadAgentsList(); await loadChannelsList(); await refreshTlsOptionsTab(); await refreshStorageBanner(); } finally { window.fetch = real; }`);
            const [found] = await page.js(LOOK) || [[]];
            for (const f of new Set(found)) page.problem('got through', f);
            await page.js("document.getElementById('customConfirmOk').click()");
        }
        page.step = 'icon opened on its own';
        const head = await page.js("const r = await fetch('/api/dashboard/icon/plex'); return [r.status, r.headers.get('content-type'), r.headers.get('x-content-type-options')]");
        if (String(head) !== '200,image/png,nosniff') page.problem('icon', head);
        if (met < 40) page.problem('weak data', `hostile text was on the page in only ${met} of ${count} steps`);
    } catch (e) {
        page.problem('stopped', e.stack);
    }
    const bad = page.problems.filter(p => ['script ran', 'got through', 'dialog', 'stopped', 'weak data', 'icon', 'page error', 'step failed', 'other host'].includes(p.kind));
    console.log(`${bad.length ? 'FAIL' : 'ok  '} hostile texts, ${name}: ${count} steps, on the page in ${met}`);
    for (const line of new Set(bad.map(p => `     ${p.step}: ${p.kind}: ${p.text}`))) console.log(line);
    failed += bad.length;
    await page.close();
}
await chrome.stop();
process.exit(failed ? 1 : 0);
