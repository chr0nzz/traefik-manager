import argparse
import datetime
import json
import re
import sys
import urllib.error
import urllib.parse
import urllib.request
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from typing import NamedTuple

ROOT = Path(__file__).resolve().parent.parent
LIMIT = 64 * 1024 * 1024
SECONDS = 30
TRIES = 3
TABLE_DAYS = 60
STABLE = re.compile(r'v?\d+(?:\.\d+)*')
INDEX = 'application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json'

FROZEN = {
    'contract/agent-v1': 'the released agent 1.17.1, the tests compare with it',
    'contract/host-v1': 'the released Traefik Manager 1.17.1, the tests compare with it',
    'contract/recorder': 'records the answers of 1.17.1 with the packages of its image',
    'contract/upgrade/fixtures': 'files written by old releases',
}


class Hold(NamedTuple):
    version: str
    reason: str
    line: str = ''


ALLOWED = {
    ('npm', 'vite'): Hold('6.4.6', 'vitepress 1 does not work with a newer major version', '6'),
    ('module', 'go.yaml.in/yaml/v3'): Hold('v3.0.6', 'third_party/goyaml is a patched copy of version 3, all YAML code is built on it', 'v3'),
    ('ci', 'python 3.11'): Hold('3.11', 'the Go tests run the released 1.17.1 with the packages of its image'),
}


class Pin(NamedTuple):
    kind: str
    name: str
    version: str
    where: str
    lock: str = ''


class Silent(Exception):
    pass


class Missing(Silent):
    pass


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *_):
        return None


class SecureRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        if not newurl.startswith('https://'):
            raise Silent(f'{req.full_url} leads to {newurl}')
        return super().redirect_request(req, fp, code, msg, headers, newurl)


def fetch(url, headers=None, method='GET', follow=True):
    opener = urllib.request.build_opener(SecureRedirect if follow else NoRedirect)
    request = urllib.request.Request(url, headers={'User-Agent': 'traefik-manager-check-latest', **(headers or {})}, method=method)
    said = ''
    for _ in range(TRIES):
        try:
            with opener.open(request, timeout=SECONDS) as answer:
                body = answer.read(LIMIT + 1)
                if len(body) > LIMIT:
                    raise Silent(f'{url}: the answer is too large')
                return body, answer.headers
        except urllib.error.HTTPError as e:
            if not follow and e.code in (301, 302, 303, 307, 308):
                return b'', e.headers
            if e.code in (404, 410):
                raise Missing(f'{url}: {e.code}') from None
            said = f'{url}: {e.code}'
        except (urllib.error.URLError, OSError) as e:
            said = f'{url}: {e}'
    raise Silent(said)


def read_json(url, headers=None):
    body, _ = fetch(url, headers)
    try:
        return json.loads(body)
    except ValueError:
        raise Silent(f'{url}: the answer is not JSON') from None


def number(version):
    return tuple(int(n) for n in re.findall(r'\d+', version))


def newest(versions):
    stable = [v for v in versions if STABLE.fullmatch(v)]
    if not stable:
        raise Silent('no stable version in the answer')
    return max(stable, key=number)


def frozen(path):
    return any(path == name or path.startswith(name + '/') for name in FROZEN)


def files(root, *patterns):
    found = {p for pattern in patterns for p in root.glob(pattern) if p.is_file()}
    return [(p, p.relative_to(root).as_posix()) for p in sorted(found) if not frozen(p.relative_to(root).as_posix())]


def go_pins(root):
    for path, where in files(root, 'go.mod', 'contract/go.mod'):
        text = path.read_text()
        yield Pin('go', 'go', re.search(r'(?m)^go (\S+)$', text).group(1), where)
        for name, version in re.findall(r'(?m)^(?:require)?\s+([\w.-]+\.[\w.-]+/\S+) (v\S+)', text):
            yield Pin('module', name, version, where)


def test_tool_pins(root):
    for path, where in files(root, 'requirements*.txt'):
        for name, version in re.findall(r'(?m)^([\w.-]+)==(\S+)', path.read_text()):
            yield Pin('pypi', name, version, where)


def npm_pins(root):
    asked = json.loads((root / 'package.json').read_text())
    locked = json.loads((root / 'package-lock.json').read_text())['packages']
    for name in sorted({**asked.get('dependencies', {}), **asked.get('devDependencies', {}), **asked.get('overrides', {})}):
        yield Pin('npm', name, locked[f'node_modules/{name}']['version'], 'package-lock.json')


def browser_pins(root):
    where = 'scripts/vendor-assets.sha256'
    for url in re.findall(r'(?m)^[0-9a-f]{64}  (\S+)$', (root / where).read_text()):
        if npm := re.fullmatch(r'https://registry\.npmjs\.org/((?:@[^/]+/)?[^/]+)/-/[^/]+?-(\d[^/]*)\.tgz', url):
            yield Pin('npm', npm.group(1), npm.group(2), where)
        elif cdn := re.fullmatch(r'https://cdnjs\.cloudflare\.com/ajax/libs/([^/]+)/([^/]+)/\S+', url):
            yield Pin('cdnjs', cdn.group(1), cdn.group(2), where)
        elif release := re.fullmatch(r'https://github\.com/([^/]+/[^/]+)/releases/download/([^/]+)/\S+', url):
            yield Pin('release', release.group(1), release.group(2), where)
        else:
            raise SystemExit(f'{where}: do not know how to look up {url}')
    for path, where in files(root, 'scripts/setup-assets.sh'):
        for version in re.findall(r'(?m)^TAILWIND=(\S+)$', path.read_text()):
            yield Pin('release', 'tailwindlabs/tailwindcss', f'v{version}', where)


def workflow_pins(root):
    for path, where in files(root, '.github/workflows/*.yml', 'Makefile'):
        text = path.read_text()
        for name, sha, version in re.findall(r'(?m)^\s*(?:- )?uses: ([\w.-]+/[\w.-]+)@(\S+)(?: # (\S+))?$', text):
            if not re.fullmatch(r'[0-9a-f]{40}', sha) or not re.fullmatch(r'v\d+\.\d+\.\d+', version):
                raise SystemExit(f'{where}: {name} needs a commit and its full version, such as "@<40 characters> # v1.2.3"')
            yield Pin('action', name, version, where, sha)
        for name, version in re.findall(r'go install (\S+)@(\S+)', text):
            yield Pin('module', re.sub(r'/cmd/.*', '', name), version, where)
        for version in re.findall(r'\bacorn@(\d\S*)|(?m:^ACORN_VERSION = (\S+)$)', text):
            yield Pin('npm', 'acorn', ''.join(version), where)
        for tool, version in re.findall(r'(?m)^\s*(node|python)-version: "?([\d.]+)"?$', text):
            yield Pin('ci', f'python {version}' if (tool, version) == ('python', '3.11') else tool, version, where)


def image_pins(root):
    exact = r'\d+\.\d+(?:\.\d+)?(?:-[\w.]+)*'
    places = files(root, 'Dockerfile*', 'contract/**/Dockerfile', 'contract/**/*.py', 'docs/**/*.md', 'internal/**/*.go', 'static/js/*.js', 'docker-compose.yml')
    for path, where in places:
        if '/testdata/' in where or where.endswith('_test.go') or 'node_modules' in where:
            continue
        text = path.read_text()
        seen = re.findall(rf'(?m)\bFROM (?:--platform=\S+ )?([\w./-]+):({exact})(?:@(sha256:[0-9a-f]{{64}}))?', text)
        seen += re.findall(rf"(?m)^BASE = '([\w./-]+):({exact})(?:@(sha256:[0-9a-f]{{64}}))?'$", text)
        seen += re.findall(r'\bimage: ([\w./-]+):([\w.-]+)@(sha256:[0-9a-f]{64})', text)
        for name, tag, digest in seen:
            yield Pin('image', name, tag, where, digest)


def pins(root):
    found = {}
    for source in (go_pins, test_tool_pins, npm_pins, browser_pins, workflow_pins, image_pins):
        for pin in source(root):
            found.setdefault(pin[:3] + pin[4:], []).append(pin.where)
    return [Pin(kind, name, version, ', '.join(dict.fromkeys(where)), lock) for (kind, name, version, lock), where in found.items()]


def latest_go(_pin):
    return newest(entry['version'].removeprefix('go') for entry in read_json('https://go.dev/dl/?mode=json') if entry['stable'])


def latest_module(pin):
    def ask(name):
        return read_json(f"https://proxy.golang.org/{re.sub('[A-Z]', lambda m: '!' + m.group().lower(), name)}/@latest")['Version']

    version = ask(pin.name)
    if pin[:2] in ALLOWED and version != pin.version:
        return version
    base, major = re.fullmatch(r'(.+?)(?:/v(\d+))?', pin.name).groups()
    try:
        following = ask(f'{base}/v{int(major or 1) + 1}')
    except Missing:
        return version
    return following if STABLE.fullmatch(following) else version


def latest_npm(pin):
    line = ALLOWED[pin[:2]].line if pin[:2] in ALLOWED else ''
    name = urllib.parse.quote(pin.name, safe='@')
    newest_of_all = read_json(f'https://registry.npmjs.org/-/package/{name}/dist-tags')['latest']
    if not line:
        return newest_of_all
    every = read_json(f'https://registry.npmjs.org/{name}', {'Accept': 'application/vnd.npm.install-v1+json'})['versions']
    in_line = newest(v for v in every if v.split('.')[0] == line)
    return newest_of_all if in_line == pin.version else in_line


def latest_pypi(pin):
    return read_json(f'https://pypi.org/pypi/{pin.name}/json')['info']['version']


def latest_cdnjs(pin):
    return read_json(f'https://api.cdnjs.com/libraries/{pin.name}?fields=version')['version']


def latest_release(pin):
    url = f'https://github.com/{pin.name}/releases/latest'
    _, headers = fetch(url, method='HEAD', follow=False)
    tag = re.fullmatch(r'https://github\.com/[^/]+/[^/]+/releases/tag/([^/]+)', headers.get('Location') or '')
    if not tag:
        raise Silent(f'{url}: no release')
    return urllib.parse.unquote(tag.group(1))


def commit_of(name, tag):
    url = f'https://github.com/{name}.git/info/refs?service=git-upload-pack'
    body, _ = fetch(url)
    refs = {ref.decode(): sha.decode() for sha, ref in re.findall(rb'([0-9a-f]{40}) (refs/tags/[^\n\0]+)', body)}
    sha = refs.get(f'refs/tags/{tag}^{{}}') or refs.get(f'refs/tags/{tag}')
    if not sha:
        raise Silent(f'{url}: there is no tag {tag}')
    return sha


def latest_action(pin):
    if commit_of(pin.name, pin.version) != pin.lock:
        return f'{pin.version} is another commit than {pin.lock[:12]}'
    return latest_release(pin)


def latest_ci(pin):
    if pin.name == 'node':
        return newest(r['version'].split('.')[0].removeprefix('v') for r in read_json('https://nodejs.org/dist/index.json') if r['lts'])
    versions = read_json('https://raw.githubusercontent.com/actions/python-versions/main/versions-manifest.json')
    return '.'.join(newest(v['version'] for v in versions if v['stable']).split('.')[:2])


def latest_image(pin):
    name = pin.name.removeprefix('docker.io/')
    if '.' in name.split('/')[0]:
        raise Silent(f'{pin.name}: only Docker Hub is known')
    name = name if '/' in name else f'library/{name}'
    token = read_json(f'https://auth.docker.io/token?service=registry.docker.io&scope=repository:{name}:pull')['token']
    headers = {'Authorization': f'Bearer {token}', 'Accept': INDEX}
    shape = re.compile(re.sub(r'\d+', r'\\d+', re.escape(pin.version)))
    tags = [t for t in read_json(f'https://registry-1.docker.io/v2/{name}/tags/list', headers)['tags'] if shape.fullmatch(t)]
    if not tags:
        raise Silent(f'{pin.name}: no tag like {pin.version}')
    tag = max(tags, key=number)
    if tag == pin.version and pin.lock:
        _, answer = fetch(f'https://registry-1.docker.io/v2/{name}/manifests/{tag}', headers, 'HEAD')
        digest = answer.get('Docker-Content-Digest') or ''
        if digest != pin.lock:
            return f'{tag} was built again: {digest}'
    return tag


LOOKUP = {
    'go': latest_go, 'module': latest_module, 'npm': latest_npm, 'pypi': latest_pypi, 'cdnjs': latest_cdnjs, 'release': latest_release,
    'action': latest_action, 'ci': latest_ci, 'image': latest_image,
}


def judge(pin, latest):
    held = ALLOWED.get(pin[:2])
    if latest == pin.version:
        return 'not needed' if held else 'ok'
    if not held or held.version != pin.version:
        return 'BEHIND'
    if held.line and latest.split('.')[0] == held.line:
        return 'BEHIND'
    return 'allowed'


def look_up(pin):
    try:
        return pin, LOOKUP[pin.kind](pin), ''
    except Silent as e:
        return pin, '', str(e)
    except (KeyError, TypeError, AttributeError, ValueError) as e:
        return pin, '', f'{pin.kind} {pin.name}: an answer nobody expected ({type(e).__name__}: {e})'


def old_table(root, today):
    where = 'internal/readiness/clients.go'
    path = Path(root) / where
    if not path.is_file():
        return []
    found = re.search(r'ClientsChecked = "(\d{4}-\d{2}-\d{2})"', path.read_text())
    checked = datetime.date.fromisoformat(found.group(1)) if found else None
    if checked and checked <= today <= checked + datetime.timedelta(days=TABLE_DAYS):
        return []
    return [f'the list of clients without post-quantum encryption was checked on {checked}, look again and set ClientsChecked\n    in {where}']


def main(root=ROOT):
    parser = argparse.ArgumentParser(description='Compare every pinned version with its latest stable release. '
                                                 'Ends with 1 when something is behind, with 2 when a registry does not answer.')
    parser.parse_args()
    found = pins(root)
    unused = [f'{kind} {name}' for kind, name in ALLOWED if not any(p[:2] == (kind, name) for p in found)]
    with ThreadPoolExecutor(8) as pool:
        answers = sorted(pool.map(look_up, found))
    behind, silent, held_back = [], [], 0
    for pin, latest, error in answers:
        state = judge(pin, latest) if latest else 'NO ANSWER'
        print(f'{state:10} {pin.kind:8} {pin.name:38} {pin.version:22} {latest or error}')
        if state == 'BEHIND':
            behind.append(f'{pin.kind} {pin.name} {pin.version}, latest: {latest}\n    in {pin.where}')
        elif state == 'not needed':
            behind.append(f'{pin.kind} {pin.name} is the latest, remove it from ALLOWED')
        elif state == 'allowed':
            held_back += 1
        elif state == 'NO ANSWER':
            silent.append(error)
    behind += old_table(root, datetime.date.today())
    behind += [f'{name} is not used any more, remove it from ALLOWED' for name in unused]
    print()
    for (kind, name), held in ALLOWED.items():
        print(f'allowed: {kind} {name} {held.version}, {held.reason}')
    for path, reason in FROZEN.items():
        print(f'frozen:  {path}, {reason}')
    if behind:
        print('\nBehind:\n' + '\n'.join(behind), file=sys.stderr)
    if silent:
        print('\nNo answer, so nothing is known about these:\n' + '\n'.join(silent), file=sys.stderr)
    if behind or silent:
        return 1 if behind else 2
    print(f'\n{len(found)} pins: {len(found) - held_back} are the latest release, {held_back} are allowed to stay')
    return 0


if __name__ == '__main__':
    sys.exit(main())
