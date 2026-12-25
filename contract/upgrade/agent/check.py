import argparse
import json
import os
import subprocess
import sys
import time

from lab import HERE, IMAGE, ROOT, Agent, Lab, listing, sh

OWN = {'backups/.git-push.lock', 'backups/.acme-store.lock'}


def v2_image(lab):
    where = lab.work / 'image'
    where.mkdir()
    subprocess.run(['go', 'build', '-trimpath', '-ldflags', '-s -w', '-o', where / 'tma', './cmd/tma'], cwd=ROOT, check=True,
                   env={**os.environ, 'CGO_ENABLED': '0'})
    (where / 'docker-entrypoint.sh').write_bytes((ROOT / 'scripts' / 'docker-entrypoint.sh').read_bytes())
    return lab.build('v2', '''FROM alpine:3.25.1
RUN apk add --no-cache git ca-certificates curl tzdata su-exec && mkdir -p /app/config /app/backups
COPY tma docker-entrypoint.sh /usr/local/bin/
RUN chmod +x /usr/local/bin/tma /usr/local/bin/docker-entrypoint.sh
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
CMD ["tma"]
''', where)


def different(before, after):
    skip = lambda k: k in OWN or k.startswith('remote/') or k == 'remote'
    out = [f'{k} gone' for k in before if k not in after]
    out += [f'{k} new' for k in after if k not in before and not skip(k)]
    out += [f'{k} changed {before[k][:3]} {after[k][:3]}' for k in before if k in after and not skip(k) and before[k] != after[k]]
    return sorted(out)


def owners(rows, uid, only=('config', 'backups', 'traefik')):
    return [f'{k} {v[:3]}' for k, v in rows.items() if k.startswith(only) and '/' in k and v[1:3] != [uid, uid]]


class Case:
    def __init__(self, lab, git_image, version, kind):
        self.lab, self.git_image, self.kind = lab, git_image, kind
        self.left = json.loads((HERE / 'fixtures' / version / f'{kind}.json').read_text())
        self.folder = lab.work / f'{version}-{kind}'
        self.folder.mkdir()
        packed = HERE / 'fixtures' / version / f'{kind}.tar.gz'
        sh('docker', 'run', '--rm', '--network', 'none', '-v', f'{self.folder}:/w', '-v', f'{packed}:/in.tar.gz:ro', git_image,
           'tar', '--numeric-owner', '-xzpf', '/in.tar.gz', '-C', '/w')
        sh('docker', 'run', '--rm', '--network', 'none', '-v', f'{self.folder}:/w', git_image, 'chmod', '777', '/w/remote')
        self.problems = []

    def want(self, ok, text):
        if not ok:
            self.problems.append(str(text)[:400])

    def agent(self, image, puid=None):
        return Agent(self.lab, image, self.folder, single=self.kind == 'single', puid=self.left['puid'] if puid is None else puid)

    def text(self, path):
        return sh('docker', 'run', '--rm', '--network', 'none', '-v', f'{self.folder}:/w:ro', self.git_image, 'cat', '/w/' + path)

    def keys(self, agent, who):
        self.want(agent.ask('GET', '/api/configs', key=self.left['phone'])[0] == 200, f'{who}: the old key is refused')
        self.want(agent.ask('GET', '/api/configs', key=self.left['gone'])[0] == 401, f'{who}: a deleted key works')

    def push(self, agent, who, port):
        before = self.lab.git(self.git_image, self.folder / 'remote', 'log', '--format=%H', 'main').split()
        text = self.text('config/dynamic.yml')
        at = text.index('http://10.0.0.10:') + len('http://10.0.0.10:')
        agent.must('POST', '/api/configs', {'name': 'dynamic.yml', 'content': f'{text[:at]}{port}{text[at + 4:]}'})
        agent.must('POST', '/api/backup/git/push', {})
        after = self.lab.git(self.git_image, self.folder / 'remote', 'log', '--format=%H', 'main').split()
        self.want(after[1:] == before, f'{who}: the history does not go on ({len(before)}, {len(after)})')
        self.want(f':{port}' in self.lab.git(self.git_image, self.folder / 'remote', 'show', 'main:dynamic/dynamic.yml'), f'{who}: the push misses the change')

    def run(self, v1, v2):
        server = self.lab.git_server(self.git_image, self.folder / 'remote')
        uid = int(self.left['puid'] or 0)
        before = listing(self.git_image, self.folder)
        for i in (1, 2):
            a = self.agent(v2)
            for path in ('/api/configs', '/api/static', '/api/backups', '/api/keys', '/api/backup/git/commits', '/api/traefik/certs', '/api/static/status'):
                a.must('GET', path)
            code, log = a.stop()
            self.want(code == '0', f'exit code {code}: {log[-300:]}')
            changed = different(before, listing(self.git_image, self.folder))
            self.want(not changed, f'start {i} changed {changed}')
        a = self.agent(v2)
        self.keys(a, 'v2')
        for b in self.left['backups']['backups']:
            a.must('POST', '/api/restore/' + b['name'])
            target = 'traefik/traefik.yml' if b['name'].startswith('traefik.yml.') else 'config/' + b['name'].rsplit('.', 2)[0]
            self.want(self.text(target) == self.text('backups/backups/' + b['name']), f'{b["name"]} was not restored')
        self.push(a, 'v2', 9001)
        made = a.must('POST', '/api/keys', {'name': 'made by v2'})['key']
        a.stop()
        wrong = owners(listing(self.git_image, self.folder), uid) if uid else []
        self.want(not wrong, f'owner after v2: {wrong[:6]}')
        time.sleep(1.1)
        a = self.agent(v1)
        self.keys(a, 'v1 again')
        self.want(a.ask('GET', '/api/configs', key=made)[0] == 200, 'v1 refuses a key made by v2')
        self.push(a, 'v1 again', 9002)
        a.must('POST', '/api/restore/' + self.left['backups']['backups'][0]['name'])
        a.stop(1)
        if not uid:
            self.root_to_puid(v2)
        self.lab.stop(server, 1)
        return self.problems

    def root_to_puid(self, v2):
        try:
            a = self.agent(v2, puid='1500')
        except RuntimeError as e:
            self.want('is not writable by that user' in str(e), f'PUID on a folder of root: {e}')
            return
        self.want(False, f'PUID started on a folder of root: {a.ask("GET", "/api/keys")}')
        a.stop()


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('versions', nargs='*')
    a = ap.parse_args()
    all_versions = sorted((p.name for p in (HERE / 'fixtures').iterdir()), key=lambda v: [int(x) for x in v.split('.')])
    failed = 0
    with Lab() as lab:
        git_image, v2 = lab.git_image(), v2_image(lab)
        for version in a.versions or all_versions:
            for f in sorted((HERE / 'fixtures' / version).glob('*.json')):
                c = Case(lab, git_image, version, f.stem)
                problems = c.run(f'{IMAGE}:{version}', v2)
                failed += bool(problems)
                print(f'{version} {f.stem}: ' + ('; '.join(problems) if problems else 'ok'), flush=True)
    return 1 if failed else 0


if __name__ == '__main__':
    sys.exit(main())
