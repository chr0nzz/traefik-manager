import { cpSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..', '..');
const [out, kind] = process.argv.slice(2);
if (!out || !['plain', 'hostile'].includes(kind)) {
    console.error('usage: node data.mjs <folder> plain|hostile');
    process.exit(2);
}
const hostile = kind === 'hostile';

const PIXEL = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==';
const TRICKS = [
    v => `${v}<img src=x onerror=pwned('${v}')><tm-pwned>`,
    v => `${v}" data-pwned="1" onmouseover="pwned('${v}')`,
    v => `${v}' data-pwned='1' onmouseover='pwned(1)`,
    v => `${v}');pwned(1);//`,
    v => `${v}");pwned(1);//`,
    v => `${v}&quot;);pwned(1);//&#39;);pwned(1);//`,
    v => `${v}</script><script>pwned(1)</script>`,
];
let turn = 0;
export const bad = v => (hostile ? TRICKS[turn++ % TRICKS.length](v) : v);

const files = join(out, 'files'), stub = join(out, 'fixture');
mkdirSync(join(files, 'dynamic'), { recursive: true });
mkdirSync(join(files, 'cache'), { recursive: true });
cpSync(join(root, 'contract', 'fixture'), stub, { recursive: true });
const write = (path, value) => {
    mkdirSync(dirname(path), { recursive: true });
    writeFileSync(path, typeof value === 'string' ? value : JSON.stringify(value));
};
const fixture = path => JSON.parse(readFileSync(join(root, 'contract', 'fixture', path), 'utf8'));

const PROVIDERS = ['docker', 'kubernetes', 'kubernetescrd', 'swarm', 'nomad', 'ecs', 'consulcatalog', 'redis', 'etcd', 'consul', 'zookeeper', 'http', 'internal', 'file'];
const router = (name, provider, more = {}) => ({
    entryPoints: [bad('websecure')], middlewares: [`${bad('auth')}@${provider}`], service: `${bad(name + '-svc')}`, rule: `Host(\`${bad(name)}.example.com\`)`,
    priority: 20, tls: { certResolver: bad('letsencrypt') }, status: 'enabled', using: [bad('websecure')], name: `${bad(name)}@${provider}`, provider, ...more,
});
const live = PROVIDERS.flatMap(p => [router(`${p}-one`, p), router(`${p}-two`, p, { status: 'disabled', error: [bad('the service does not exist')], namespace: bad('ns') })]);
write(join(stub, 'traefik-api/http/routers.json'), [...fixture('traefik-api/http/routers.json'), ...live]);
write(join(stub, 'traefik-api/http/services.json'), [...fixture('traefik-api/http/services.json'),
    ...PROVIDERS.map(p => ({ loadBalancer: { servers: [{ url: `http://10.1.0.1/${bad('x')}` }, { url: 'http://10.1.0.2' }], passHostHeader: true }, status: 'enabled',
        usedBy: [`${bad(p)}@${p}`], serverStatus: { [`http://10.1.0.1/${bad('x')}`]: 'UP', 'http://10.1.0.2': 'DOWN' }, name: `${bad(p + '-svc')}@${p}`, provider: p, type: 'loadbalancer' })),
    { weighted: { services: [{ name: bad('app-service'), weight: 1 }] }, status: 'enabled', name: 'pool@file', provider: 'file', type: 'weighted' },
    { status: 'disabled', error: [bad('broken')], name: `${bad('broken')}@docker`, provider: 'docker', type: 'loadbalancer' }]);
write(join(stub, 'traefik-api/http/middlewares.json'), [...fixture('traefik-api/http/middlewares.json'),
    ...PROVIDERS.map(p => ({ headers: { customRequestHeaders: { [bad('X-Test')]: bad('v') } }, status: 'enabled', usedBy: [], name: `${bad('mw-' + p)}@${p}`, provider: p, type: 'headers' }))]);
write(join(stub, 'traefik-api/udp/routers.json'), [{ entryPoints: ['dns'], service: 'dns', status: 'enabled', using: ['dns'], name: `${bad('dns')}@file`, provider: 'file' }]);
if (hostile) {
    const eps = fixture('traefik-api/entrypoints.json');
    write(join(stub, 'traefik-api/entrypoints.json'), [...eps, { name: bad('lan'), address: `:8443${bad('')}` }]);
    write(join(stub, 'traefik-api/version.json'), { Version: bad('3.8.3'), Codename: bad('x'), startDate: '2026-01-01T00:00:00Z' });
    const release = 'external/api.github.com/repos/chr0nzz/traefik-manager/releases/latest.json';
    write(join(stub, release), { ...fixture(release), tag_name: 'v99.0.0', body: `${bad('# notes')}\n- **${bad('b')}** \`${bad('c')}\` [${bad('d')}](https://example.com/${bad('e')}) [x](javascript:pwned(1))\n> [!NOTE]\n> ${bad('q')}\n\n| ${bad('h')} |\n|---|\n| ${bad('i')} |` });
}

write(join(stub, 'services/crowdsec/v1/watchers/login.POST.json'), { code: 200, token: 'browser-test', expire: '2099-01-01T00:00:00Z' });
const alerts = fixture('services/crowdsec/v1/alerts.json');
const now = new Date().toISOString();
write(join(stub, 'services/crowdsec/v1/alerts.json'), [...alerts, ...[1, 2, 3, 4, 5, 6, 7].map(n => ({
    id: 100 + n, uuid: `b-${n}`, scenario: `crowdsecurity/${bad('http-probing')}`, events_count: n, machine_id: bad('m1'), message: bad('probing'), start_at: now, stop_at: now, created_at: now,
    source: { ip: `198.51.100.${n}`, scope: 'Ip', value: `198.51.100.${n}`, cn: hostile ? '<b' : 'DE', as_name: bad('Example AS'), as_number: bad('64500') },
    meta: [{ key: 'target_fqdn', value: bad('["app.example.com"]') }, { key: 'traefik_router_name', value: JSON.stringify([bad('app@file')]) }, { key: 'target_uri', value: JSON.stringify([`/${bad('p')}`]) },
        { key: 'user_agent', value: JSON.stringify([bad('curl/8')]) }, { key: 'method', value: '["GET"]' }, { key: 'status', value: '["404"]' }, { key: 'target_user', value: JSON.stringify([bad('root')]) }],
    decisions: [{ id: 500 + n, origin: 'crowdsec', type: 'ban', scope: 'Ip', value: `198.51.100.${n}`, duration: '3h', scenario: `crowdsecurity/${bad('http-probing')}` }],
}))]);

const agent = join(stub, 'services/agent/api');
write(join(agent, 'configs.json'), { ...fixture('services/agent/api/configs.json'), single: false, unreadable: [
    { name: bad('linked.yml'), code: 'link_owner', error: `the link ${bad('/etc/linked.yml')} belongs to another user`, params: { file: bad('linked.yml'), link: bad('/etc/linked.yml'), uid: 1001 } },
    { name: bad('secret.yml'), code: 'later_code', error: bad('permission denied') }] });
write(join(agent, 'traefik/entrypoints.json'), fixture('traefik-api/entrypoints.json'));
write(join(agent, 'traefik/middlewares.json'), { http: [], tcp: [] });
write(join(agent, 'traefik/overview.json'), fixture('traefik-api/overview.json'));
write(join(agent, 'traefik/version.json'), { Version: '3.8.3' });
write(join(agent, 'traefik/ping.json'), { ok: true, latency_ms: 1 });
write(join(agent, 'traefik/logs.json'), { lines: [] });
write(join(agent, 'traefik/certs.json'), { certs: [] });
write(join(agent, 'traefik/plugins.json'), []);
write(join(agent, 'backups.json'), []);
write(join(agent, 'static/status.json'), { configured: true, writable: true, restart_method: 'proxy' });
write(join(agent, 'info.json'), { version: '2.0.0' });
write(join(agent, 'events.json'), { events: [] });
write(join(agent, 'backup/git/status.json'), { enabled: false, configured: false });
write(join(agent, 'backup/git/commits.json'), []);
write(join(agent, 'crowdsec/decisions.json'), []);
write(join(agent, 'crowdsec/status.json'), { configured: false });
write(join(agent, 'crowdsec/alerts.json'), []);

const y = JSON.stringify;
const route = (name, more = '') => `    ${y(name)}:\n      rule: ${y(`Host(\`${bad('host')}.example.com\`)`)}\n      entryPoints: [${y(bad('websecure'))}]\n      service: ${y(name + '-svc')}\n${more}`;
const service = name => `    ${y(name + '-svc')}:\n      loadBalancer:\n        servers:\n          - url: ${y(`http://10.0.0.1:80/${bad('u')}`)}\n          - url: http://10.0.0.2\n`;
const names = ['plex', 'grafana', 'home-assistant', 'sonarr', 'gitea', 'pihole', 'nextcloud'].map(bad);
write(join(files, 'dynamic/a.yml'), `http:\n  routers:\n${names.map((n, i) => route(n, i ? '' : `      middlewares: [${y(bad('chain'))}]\n      tls: {certResolver: ${y(bad('letsencrypt'))}, options: ${y(bad('modern'))}}\n`)).join('')}`
    + `  services:\n${names.map(service).join('')}    pool:\n      weighted:\n        services: [{name: ${y(names[0] + '-svc')}, weight: 2}, {name: ${y(names[1] + '-svc')}, weight: 1}]\n`
    + `  middlewares:\n    ${y(bad('chain'))}:\n      headers: {customRequestHeaders: {${y(bad('X-A'))}: ${y(bad('v'))}}}\n    ${y(bad('login'))}:\n      forwardAuth: {address: ${y(`http://auth/${bad('a')}`)}}\n    ${y(bad('plugged'))}:\n      plugin: {demo: {key: ${y(bad('k'))}}}\n`
    + `tls:\n  options:\n    ${y(bad('modern'))}: {minVersion: VersionTLS13, cipherSuites: [${y(bad('TLS_AES_128_GCM_SHA256'))}]}\n`);
write(join(files, 'dynamic', hostile ? "b'\"&amp;<img src=x onerror=pwned(1)>.yml" : 'b.yml'),
    `tcp:\n  routers:\n    ${y(bad('db'))}: {rule: 'HostSNI(\`db.example.com\`)', entryPoints: [postgres], service: db}\n  services:\n    db: {loadBalancer: {servers: [{address: '10.0.0.20:5432'}]}}\nudp:\n  routers:\n    ${y(bad('dns'))}: {entryPoints: [dns], service: dns}\n  services:\n    dns: {loadBalancer: {servers: [{address: '10.0.0.21:53'}]}}\n`);
write(join(files, 'dynamic', hostile ? '<svg onload=pwned(1)>broken.yml' : 'broken.yml'), `http: [${y(bad('not a map'))}]\n`);

const over = Object.fromEntries(names.map((n, i) => [`a.yml::${n}`, [
    { icon_type: 'url', icon_url: hostile ? '/static/icons/icon.png" onload="pwned(\'icon\')" data-pwned="1' : `data:image/png;base64,${PIXEL}`, display_name: bad('shown'), group: bad('My group') },
    { icon_type: 'slug', icon_slug: hostile ? 'plex" onerror="pwned(1)' : 'plex' },
    { url: hostile ? 'javascript:pwned(1)' : 'https://example.com/' }, { hidden: true }, {}, {}, {}][i]]));
write(join(files, 'dashboard.yml'), { custom_groups: [{ name: bad('My group') }], route_overrides: { ...over, ...Object.fromEntries(Object.entries(over).map(([k, v]) => [k.slice(7), v])) } });
const png = Buffer.from(PIXEL, 'base64');
for (const slug of ['plex', 'grafana', 'home-assistant', 'gitea']) writeFileSync(join(files, 'cache', `${slug}.png`), png);

write(join(files, 'traefik.yml'), readFileSync(join(root, 'contract/fixture/config/traefik.yml'), 'utf8')
    + `experimental:\n  plugins:\n    ${y(bad('demo'))}: {moduleName: ${y(`github.com/acme/${bad('demo')}`)}, version: ${y(bad('v1.0.0'))}}\n`);
write(join(files, 'acme.json'), readFileSync(join(root, 'contract/fixture/config/acme.json'), 'utf8'));
const lines = [];
for (let i = 0; i < 120; i++) {
    lines.push(JSON.stringify({ ClientHost: hostile && i % 9 === 0 ? bad('203.0.113.9') : `203.0.113.${i % 20}`, DownstreamStatus: [200, 200, 304, 404, 500][i % 5], Duration: 1000000 * (i % 900 + 1), RequestHost: bad('app.example.com'),
        RequestMethod: hostile && i % 11 === 0 ? bad('GET') : 'GET', RequestPath: `/${bad('p' + (i % 7))}`, RequestProtocol: 'HTTP/2.0', RouterName: `${bad('app')}@file`, ServiceName: `${bad('app-service')}@file`, StartUTC: new Date(Date.now() - (120 - i) * 9000).toISOString(),
        entryPointName: bad('websecure'), TLSVersion: '1.3', TLSCurve: i % 2 ? 'X25519MLKEM768' : 'X25519', time: new Date().toISOString() }));
}
if (hostile) lines.push(JSON.stringify({ ClientHost: '203.0.113.1', DownstreamStatus: '<img src=x onerror=pwned(1)><tm-pwned>', Duration: 1, RequestHost: 'x', RequestMethod: 'GET', RequestPath: '/s', StartUTC: now }), "<img src=x onerror=pwned('raw')>");
write(join(files, 'access.log'), lines.join('\n') + '\n');
write(join(files, 'notifications.yml'), { notifications: Array.from({ length: 8 }, (_, i) => ({ id: i + 1, ts: '2026-12-20 10:00:00', type: ['success', 'warning', 'error', 'info'][i % 4], msg: bad('Something happened'), category: ['config', 'agent', 'certs', 'backup'][i % 4] })), next_id: 9 });

const base = readFileSync(join(root, 'contract/fixture/config/manager.yml'), 'utf8').replaceAll('{{TRAEFIK}}', 'http://stub:9000').replaceAll('{{CONFIG}}', '/config').replaceAll('{{LOGS}}', '/config');
const tabs = ['dashboard', 'routemap', 'docker', 'kubernetes', 'swarm', 'nomad', 'ecs', 'consulcatalog', 'redis', 'etcd', 'consul', 'zookeeper', 'http_provider', 'file_external', 'internal', 'certs', 'tls', 'crowdsec', 'plugins', 'logs', 'static'];
write(join(files, 'manager.yml'), base + `visible_tabs: {${tabs.map(t => `${t}: true`).join(', ')}}
ui_prefs: {showRouteIcons: true, showApiLink: true}
crowdsec_enabled: true
crowdsec_lapi_url: http://stub:9000/_/crowdsec
crowdsec_api_key: k
crowdsec_machine_id: m
crowdsec_machine_password: p
git_backup_enabled: true
git_backup_repo: https://git.example.test/backup.git
git_backup_branch: ${y(bad('main'))}
mw_templates: []
notification_channels:
- {id: ch1, name: ${y(bad('Home'))}, kind: ntfy, enabled: true, url: ${y(`https://ntfy.sh/${bad('t')}`)}, categories: [config], min_severity: info, digest: immediate, quiet_hours: '', break_through: false}
`);
