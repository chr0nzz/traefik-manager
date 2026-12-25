import os
import platform
import re
import shutil
import stat
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

with open(os.path.join(ROOT, 'scripts', 'setup-assets.sh'), encoding='utf-8') as fh:
    TAILWIND_VERSION = re.search(r'^TAILWIND=(\S+)$', fh.read(), re.M).group(1)

FETCH = '''#!/bin/sh
set -e
echo "$*" >> "$REPO_LOG"
if [ "$1" != "--tar-xz" ]; then
  mkdir -p "$(dirname "$2")"
  case "$1" in */tailwindcss-*) cp "$TAILWIND_STUB" "$2"; exit 0 ;; esac
  echo asset > "$2"
  exit 0
fi
P="$3/package"
[ -e "$P" ] && { echo "package already there" >&2; exit 1; }
[ -n "$FAIL_FETCH" ] && case "$2" in *$FAIL_FETCH*) mkdir -p "$P"; exit 1 ;; esac
mkdir -p "$P/files" "$P/min/vs" "$P/dist/browser" "$P/themes"
for f in dist/browser/standalone.js dist/dagre.min.js LICENSE THIRD_PARTY_NOTICES ThirdPartyNotices.txt; do echo x > "$P/$f"; done
for f in Light Dark; do echo '{}' > "$P/themes/GitHub $f.json"; done
for w in regular bold fill thin light duotone; do
  mkdir -p "$P/src/$w"
  echo 'url("./Phosphor.woff2")' > "$P/src/$w/style.css"
  echo x > "$P/src/$w/Phosphor-$w.woff2"
  echo x > "$P/src/$w/Phosphor-$w.woff"
done
echo "url(./files/a.woff2)" > "$P/index.css"
echo x > "$P/files/a.woff2"
echo x > "$P/dist/TwemojiCountryFlags.woff2"
echo x > "$P/LICENSE.md"
'''
TAILWIND = '''#!/bin/sh
[ "$1" = --help ] && { echo "tailwindcss v@VERSION@"; exit 0; }
while [ $# -gt 0 ]; do
  [ "$1" = "-o" ] && { mkdir -p "$(dirname "$2")"; echo ".flex{display:flex}" > "$2"; }
  shift
done
'''.replace('@VERSION@', TAILWIND_VERSION)


def _shells():
    found = [[s] for s in ('sh', 'dash', 'bash') if shutil.which(s)]
    if shutil.which('busybox'):
        found.append(['busybox', 'sh'])
    return found


def _executable(path, text):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text)
    path.chmod(path.stat().st_mode | stat.S_IXUSR)


def _run(tmp_path, shell, tailwind=TAILWIND, machine='x86_64', **extra):
    repo, tmp, bin_dir = tmp_path / 'repo', tmp_path / 'tmp', tmp_path / 'bin'
    tmp.mkdir()
    (repo / 'scripts').mkdir(parents=True)
    shutil.copy(os.path.join(ROOT, 'scripts', 'setup-assets.sh'), repo / 'scripts' / 'setup-assets.sh')
    _executable(repo / 'scripts' / 'fetch-asset.sh', FETCH)
    if tailwind:
        _executable(bin_dir / 'tailwindcss', tailwind)
    _executable(bin_dir / 'uname', f'#!/bin/sh\necho {machine}\n')
    _executable(tmp_path / 'downloaded', TAILWIND)
    log = tmp_path / 'log'
    env = {**os.environ, 'PATH': f"{bin_dir}:{os.environ['PATH']}", 'TMPDIR': str(tmp), 'REPO_LOG': str(log), 'TAILWIND_STUB': str(tmp_path / 'downloaded'), **extra}
    proc = subprocess.run(shell + [str(repo / 'scripts' / 'setup-assets.sh'), '--no-program'], env=env, capture_output=True, text=True)
    assert not list(repo.glob('.tailwindcss.*')) and not list(repo.glob('static/.vendor.*')) and not list(repo.glob('static/css/.tailwind.*'))
    return proc, repo, tmp, log.read_text() if log.exists() else ''


@pytest.mark.parametrize('shell', _shells(), ids=lambda s: s[0])
def test_assets_are_unpacked_in_a_private_folder_that_is_removed(tmp_path, shell):
    proc, repo, tmp, log = _run(tmp_path, shell)
    assert proc.returncode == 0, proc.stderr
    targets = {line.split()[2] for line in log.splitlines() if line.startswith('--tar-xz')}
    assert len(targets) == 1 and os.path.dirname(targets.pop()) == str(tmp)
    assert list(tmp.iterdir()) == []
    vendor = repo / 'static' / 'vendor'
    for rel in ('phosphor.css', 'phosphor/Phosphor-bold.woff2', 'monaco/vs', 'fonts/inter.css', 'fonts/inter/a.woff2',
                'fonts/jetbrains-mono/a.woff2', 'fonts/TwemojiCountryFlags.woff2', 'scalar/standalone.js', 'scalar/LICENSE',
                'scalar/THIRD_PARTY_NOTICES', 'dagre.min.js', 'dagre-LICENSE', 'monaco/LICENSE', 'monaco/ThirdPartyNotices.txt',
                'monaco-themes/GitHub Light.json', 'monaco-themes/GitHub Dark.json', 'monaco-themes/LICENSE', 'phosphor/LICENSE',
                'fonts/inter/LICENSE', 'fonts/jetbrains-mono/LICENSE'):
        assert (vendor / rel).exists(), rel
    assert 'url(./inter/' in (vendor / 'fonts' / 'inter.css').read_text()


@pytest.mark.parametrize('shell', _shells(), ids=lambda s: s[0])
def test_a_failed_download_leaves_nothing_behind(tmp_path, shell):
    proc, _repo, tmp, _log = _run(tmp_path, shell, FAIL_FETCH='monaco')
    assert proc.returncode != 0
    assert list(tmp.iterdir()) == [] and not (_repo / 'static' / 'vendor').exists()


OLD_TAILWIND = '#!/bin/sh\n[ "$1" = --help ] && { echo "tailwindcss v3.4.17"; exit 0; }\nexit 1\n'


@pytest.mark.parametrize('shell', _shells(), ids=lambda s: s[0])
@pytest.mark.parametrize('machine, name', [('x86_64', 'x64'), ('aarch64', 'arm64'), ('arm64', 'arm64')])
def test_an_old_tailwind_of_the_machine_is_not_used(tmp_path, shell, machine, name):
    if shell[0] == 'busybox' and machine != platform.machine():
        pytest.skip('busybox can have a uname of its own')
    proc, repo, _tmp, log = _run(tmp_path, shell, tailwind=OLD_TAILWIND, machine=machine)
    assert proc.returncode == 0, proc.stderr
    assert re.search(rf'/v{re.escape(TAILWIND_VERSION)}/tailwindcss-linux-{name}(?:-musl)? ', log), log
    assert (tmp_path / 'bin' / 'tailwindcss').read_text() == OLD_TAILWIND, 'the tool of the machine was replaced'
    assert '.flex{' in (repo / 'static' / 'css' / 'tailwind.css').read_text()


def test_the_right_tailwind_of_the_machine_is_used(tmp_path):
    proc, _repo, _tmp, log = _run(tmp_path, ['sh'], machine='armv7l')
    assert proc.returncode == 0, proc.stderr
    assert '/tailwindcss-' not in log


def test_a_machine_without_tailwind_is_refused_before_anything_changes(tmp_path):
    proc, repo, _tmp, log = _run(tmp_path, ['sh'], tailwind=OLD_TAILWIND, machine='armv7l')
    assert proc.returncode == 1 and 'has no program for armv7l' in proc.stderr and 'or run this without --no-program' in proc.stderr
    assert log == '' and not (repo / 'static').exists()


def test_every_tailwind_the_script_can_ask_for_has_a_checksum():
    with open(os.path.join(ROOT, 'scripts', 'vendor-assets.sha256'), encoding='utf-8') as fh:
        sums = fh.read()
    for name in ('x64', 'x64-musl', 'arm64', 'arm64-musl'):
        assert re.search(rf'^[0-9a-f]{{64}}  \S+/v{re.escape(TAILWIND_VERSION)}/tailwindcss-linux-{name}$', sums, re.M), name


def test_a_tailwind_that_does_not_run_changes_nothing(tmp_path):
    broken = TAILWIND.replace('while [', 'echo "libstdc++.so.6: No such file" >&2; exit 127\nwhile [')
    proc, repo, _tmp, log = _run(tmp_path, ['sh'], tailwind=broken)
    assert proc.returncode == 1 and 'apk add libstdc++' in proc.stderr and 'setup-assets.sh --no-program' in proc.stderr
    assert log == '' and not (repo / 'static' / 'vendor').exists() and not (repo / 'static' / 'css' / 'tailwind.css').exists()
