import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';
import vm from 'node:vm';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const src = readFileSync(join(root, 'static', 'js', 'settings-modal.js'), 'utf8');
const grab = (head) => {
    const start = src.indexOf(head);
    if (start < 0) throw new Error(`${head} not found in settings-modal.js`);
    return src.slice(start, src.indexOf('\n}\n', start) + 2);
};

function compose(values, on, restart) {
    const els = {};
    const el = (id) => (els[id] ||= {
        value: values[id] || '', checked: false, textContent: '', style: {},
        classList: { contains: (c) => c === 'on' && on.includes(id) },
    });
    const ctx = { document: { getElementById: el }, _agentWizKey: 'k', _agentRestartMethod: restart, _parseDomainList: () => [] };
    vm.createContext(ctx);
    vm.runInContext(grab('function agentCfgChanged('), ctx);
    vm.runInContext(grab('function buildAgentCfgPayload('), ctx);
    ctx.agentCfgChanged();
    return { compose: el('agentComposeOutput').textContent, run: el('agentRunOutput').textContent, payload: ctx.buildAgentCfgPayload() };
}

let fails = 0;
const check = (label, cond) => {
    console.log(`  ${cond ? 'ok  ' : 'FAIL'} ${label}`);
    if (!cond) fails++;
};

const acme = { agCfgAcmePath: '/etc/traefik/acme.json' };
let out = compose(acme, [], 'proxy');
check('acme.json is read-only by default', out.compose.includes('- /etc/traefik/acme.json:/etc/traefik/acme.json:ro'));
check('and in the docker run line', out.run.includes('-v /etc/traefik/acme.json:/etc/traefik/acme.json:ro'));
check('the payload says read-only', out.payload.acme_writable === false);

out = compose(acme, ['agCfgAcmeWritable'], 'proxy');
check('cert removal mounts acme.json read-write', out.compose.includes('- /etc/traefik/acme.json:/etc/traefik/acme.json\n') && !out.compose.includes('acme.json:ro'));
check('and in the docker run line', out.run.includes('-v /etc/traefik/acme.json:/etc/traefik/acme.json \\') && !out.run.includes('acme.json:ro'));
check('the payload keeps the choice', out.payload.acme_writable === true);

out = compose({ ...acme, agCfgLogPath: '/var/log/traefik/access.log' }, ['agCfgAcmeWritable'], 'proxy');
check('other mounts stay read-only', out.compose.includes('access.log:/var/log/traefik/access.log:ro'));

out = compose({}, ['agCfgAcmeWritable'], 'proxy');
check('no acme.json mount without a path', !out.compose.includes('acme.json'));

process.exit(fails ? 1 : 0);
