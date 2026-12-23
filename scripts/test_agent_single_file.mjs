import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const core = readFileSync(join(root, 'static', 'js', 'core.js'), 'utf8');
const certs = readFileSync(join(root, 'static', 'js', 'certs.js'), 'utf8');

function grab(src, head) {
    const start = src.indexOf(head);
    if (start < 0) {
        console.error('could not find ' + head);
        process.exit(1);
    }
    return src.slice(start, src.indexOf('\n}\n', start) + 3);
}

class FakeSelect {
    constructor() { this.options = []; this.value = ''; }
    set innerHTML(v) { this.options = [{ value: '' }]; }
    appendChild(o) { this.options.push(o); }
}

const parts = [
    core.match(/^let _agentConfigFiles = .*$/m)[0],
    grab(core, 'function _dropConfigFilesCache('),
    grab(core, 'function _agentConfigFileNames('),
    grab(core, 'function _buildConfigSelectOptions('),
    grab(core, 'async function _populateConfigFileSelect('),
    grab(certs, 'async function _offerNewTlsFile('),
];

let failures = 0;
function check(name, got, want) {
    if (got === want) return;
    failures++;
    console.error(`${name}: got ${got}, want ${want}`);
}

async function run(name, body, offered) {
    const select = new FakeSelect();
    const document = {
        getElementById: id => (/Select$/.test(id) ? select : null),
        createElement: () => ({ value: '', textContent: '' }),
    };
    const noop = () => {};
    const args = {
        document, t: s => s, th: s => s, _activeAgent: { id: 'a1' },
        agentFetch: async () => ({ json: async () => body }),
        MULTI_CONFIG: false, CONFIG_DIR_SET: true, CONFIG_PATHS_LIST: [],
        onSvcConfigFileChange: noop, onPluginMwFileChange: noop,
        onRouteConfigFileChange: noop, onMwConfigFileChange: noop,
    };
    const api = new Function(...Object.keys(args),
        parts.join('\n') + '\nreturn { _populateConfigFileSelect, _offerNewTlsFile };')(...Object.values(args));
    for (const which of ['route', 'mw', 'service', 'pluginMw']) {
        await api._populateConfigFileSelect(which);
        check(`${name} ${which}`, select.options.some(o => o.value === '__new__'), offered);
        check(`${name} ${which} file`, select.value, 'routes.yml');
    }
    const tls = { options: [{ value: '' }, { value: '__new__' }] };
    await api._offerNewTlsFile(tls);
    check(`${name} tls`, !tls.options[1].hidden && !tls.options[1].disabled, offered);
}

const files = [{ name: 'routes.yml', content: '' }];
await run('single file', { files, single: true }, false);
await run('folder', { files, single: false }, true);
await run('older agent', { files }, true);

if (failures) process.exit(1);
console.log('ok');
