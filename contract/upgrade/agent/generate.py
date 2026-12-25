import argparse
import datetime
import json
import shutil
import sys
import time
from pathlib import Path

from lab import HERE, IMAGE, Agent, Lab, listing, newer, scrub, sh, user

VERSIONS = ['1.5.2', '1.6.1', '1.7.3', '1.8.0', '1.9.1', '1.10.3', '1.11.2', '1.12.2', '1.13.5', '1.14.2', '1.15.9', '1.16.3', '1.17.1']
PUID_SINCE = '1.15.0'

DYNAMIC = '''# made by hand
http:
  routers:
    web:
      rule: Host(`web.example.com`)  # public
      entryPoints: [websecure]
      service: web
      tls: {certResolver: letsencrypt}
    app:
      rule: Host(`app.example.com`)
      service: app
      middlewares: [secure-headers]
  services:
    web:
      loadBalancer:
        servers:
          - url: http://10.0.0.10:%s
    app:
      loadBalancer:
        servers:
          - url: http://10.0.0.11:3000
  middlewares:
    secure-headers:
      headers: {frameDeny: true}
'''
APPS = '''tcp:
  routers:
    db:
      rule: HostSNI(`db.example.com`)
      service: db
      tls: {passthrough: true}
  services:
    db:
      loadBalancer:
        servers:
          - address: 10.0.0.20:%s
'''
STATIC = '''# static
entryPoints:
  web: {address: ":80"}
  websecure: {address: ":443"}
api: {insecure: true}
%s'''


def certificate():
    from cryptography import x509
    from cryptography.hazmat.primitives import hashes, serialization
    from cryptography.hazmat.primitives.asymmetric import ec
    from cryptography.x509.oid import NameOID
    import base64
    key = ec.generate_private_key(ec.SECP256R1())
    name = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, 'web.example.com')])
    start = datetime.datetime(2026, 1, 1)
    cert = (x509.CertificateBuilder().subject_name(name).issuer_name(name).public_key(key.public_key()).serial_number(5)
            .not_valid_before(start).not_valid_after(start + datetime.timedelta(days=36500)).sign(key, hashes.SHA256()))
    pem = cert.public_bytes(serialization.Encoding.PEM)
    private = key.private_bytes(serialization.Encoding.PEM, serialization.PrivateFormat.TraditionalOpenSSL, serialization.NoEncryption())
    return base64.b64encode(pem).decode(), base64.b64encode(private).decode()


def prepare(folder, single):
    for sub in ('config', 'backups', 'traefik'):
        (folder / sub).mkdir(parents=True)
    (folder / 'config' / 'dynamic.yml').write_text(DYNAMIC % 1)
    if not single:
        (folder / 'config' / 'apps.yaml').write_text(APPS % 1)
    (folder / 'traefik' / 'traefik.yml').write_text(STATIC % '')
    cert, key = certificate()
    store = {'letsencrypt': {'Account': {'Email': 'fixture@example.com'}, 'Certificates': [
        {'domain': {'main': 'web.example.com'}, 'certificate': cert, 'key': key, 'Store': 'default'}]}}
    (folder / 'traefik' / 'acme.json').write_text(json.dumps(store, indent=2))
    (folder / 'traefik' / 'acme.json').chmod(0o600)


def drive(agent, single):
    steps = []

    def step(name, method, path, body=None, key=None):
        status, answer = agent.ask(method, path, body, **({'key': key} if key else {}))
        steps.append({'step': name, 'status': status, 'answer': scrub(json.dumps(answer))[:300]})
        return answer if status == 200 else {}

    phone = step('key phone', 'POST', '/api/keys', {'name': 'phone'})
    gone = step('key gone', 'POST', '/api/keys', {'name': 'gone'})
    step('delete a key', 'DELETE', '/api/keys/' + str(gone.get('id')))
    step('use the key', 'GET', '/api/configs', key=phone.get('key'))
    for port in (8081, 8082):
        step(f'save dynamic.yml {port}', 'POST', '/api/configs', {'name': 'dynamic.yml', 'content': DYNAMIC % port})
        if not single:
            step(f'save apps.yaml {port}', 'POST', '/api/configs', {'name': 'apps.yaml', 'content': APPS % port})
        step(f'git push {port}', 'POST', '/api/backup/git/push', {'message': f'fixture {port}'})
        time.sleep(1.1)
    step('save static', 'POST', '/api/static', {'content': STATIC % 'ping: {}\n'})
    raw = step('raw read', 'GET', '/api/routes/app/raw')
    if raw.get('raw'):
        body = {'content': raw['raw'].replace('10.0.0.11:3000', '10.0.0.11:3001')}
        if raw.get('fingerprints'):
            body['fingerprints'] = raw['fingerprints']
        step('raw save', 'POST', '/api/routes/app/raw', body)
    time.sleep(1.1)
    step('backup', 'POST', '/api/backup/create', {})
    step('git push last', 'POST', '/api/backup/git/push', {'message': 'fixture last'})
    time.sleep(1.1)
    backups = step('backups', 'GET', '/api/backups')
    commits = step('commits', 'GET', '/api/backup/git/commits')
    keys = step('keys', 'GET', '/api/keys')
    return {'steps': steps, 'phone': phone.get('key', ''), 'gone': gone.get('key', ''), 'phone_id': phone.get('id', ''),
            'backups': backups, 'commits': commits, 'keys': keys}


def generate(lab, git_image, version, kind, out_root):
    folder = lab.work / f'{version}-{kind}'
    prepare(folder, kind == 'single')
    server = lab.git_server(git_image, folder / 'remote')
    puid = ''
    if kind == 'puid':
        puid = '1500'
        sh('docker', 'run', '--rm', '--network', 'none', '-v', f'{folder}:/w', git_image, 'chown', '-R', '1500:1500', '/w/config', '/w/backups', '/w/traefik')
    agent = Agent(lab, f'{IMAGE}:{version}', folder, single=kind == 'single', puid=puid)
    try:
        done = drive(agent, kind == 'single')
        reported = agent.version
    finally:
        _, log = agent.stop(1)
        lab.stop(server, 1)
    heads = lab.git(git_image, folder / 'remote', 'log', '--format=%H %an %s', 'main').strip().splitlines()
    out = out_root / version
    out.mkdir(parents=True, exist_ok=True)
    (folder / 'remote' / 'server.py').unlink()
    sh('docker', 'run', '--rm', '--network', 'none', '-v', f'{folder}:/w', '-v', f'{out}:/out', git_image, 'sh', '-c',
       f"rm -rf /w/remote/r.git/hooks /w/backups/git-repo/.git/hooks && cd /w && tar --numeric-owner -czf /out/{kind}.tar.gz config backups traefik remote"
       f" && chown {user()[0]}:{user()[1]} /out/{kind}.tar.gz")
    files = {k: v[:3] + v[5:] for k, v in sorted(listing(git_image, folder).items()) if '/.git/' not in k and not k.startswith('remote/r.git/')}
    manifest = {'version': reported, 'image': f'{IMAGE}:{version}', 'kind': kind, 'puid': puid, 'commits_on_the_remote': heads,
                'files': files, 'log': scrub(log).splitlines()[-40:], **done}
    (out / f'{kind}.json').write_text(json.dumps(manifest, indent=1) + '\n')
    bad = [s for s in done['steps'] if s['status'] != 200]
    print(f'{version} {kind}: {len(done["steps"])} steps, {len(bad)} refused, {len(heads)} commits, {len(done["backups"] or [])} backups'
          + ''.join(f'\n    {s["step"]}: {s["status"]} {s["answer"][:120]}' for s in bad), flush=True)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('versions', nargs='*', default=VERSIONS)
    ap.add_argument('--out', default=str(HERE / 'fixtures'))
    a = ap.parse_args()
    with Lab() as lab:
        git_image = lab.git_image()
        for version in a.versions or VERSIONS:
            out = Path(a.out) / version
            if out.exists():
                shutil.rmtree(out)
            for kind in ('folder', 'single') + (('puid',) if newer(version, PUID_SINCE) else ()):
                generate(lab, git_image, version, kind, Path(a.out))


if __name__ == '__main__':
    sys.exit(main())
