import os
import shutil
import stat
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

FETCH = '''#!/bin/sh
set -e
echo "$*" >> "$REPO_LOG"
if [ "$1" != "--tar-xz" ]; then
  mkdir -p "$(dirname "$2")"
  echo asset > "$2"
  exit 0
fi
P="$3/package"
[ -e "$P" ] && { echo "package already there" >&2; exit 1; }
[ -n "$FAIL_FETCH" ] && case "$2" in *$FAIL_FETCH*) mkdir -p "$P"; exit 1 ;; esac
mkdir -p "$P/files" "$P/min/vs" "$P/dist/browser"
for f in dist/browser/standalone.js LICENSE THIRD_PARTY_NOTICES; do echo x > "$P/$f"; done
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
while [ $# -gt 0 ]; do
  [ "$1" = "-o" ] && { mkdir -p "$(dirname "$2")"; echo ".flex{display:flex}" > "$2"; }
  shift
done
'''


def _shells():
    found = [[s] for s in ('sh', 'dash', 'bash') if shutil.which(s)]
    if shutil.which('busybox'):
        found.append(['busybox', 'sh'])
    return found


def _executable(path, text):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text)
    path.chmod(path.stat().st_mode | stat.S_IXUSR)


def _run(tmp_path, shell, **extra):
    repo, tmp, bin_dir = tmp_path / 'repo', tmp_path / 'tmp', tmp_path / 'bin'
    tmp.mkdir()
    (repo / 'scripts').mkdir(parents=True)
    shutil.copy(os.path.join(ROOT, 'scripts', 'setup-assets.sh'), repo / 'scripts' / 'setup-assets.sh')
    _executable(repo / 'scripts' / 'fetch-asset.sh', FETCH)
    _executable(bin_dir / 'tailwindcss', TAILWIND)
    log = tmp_path / 'log'
    env = {**os.environ, 'PATH': f"{bin_dir}:{os.environ['PATH']}", 'TMPDIR': str(tmp), 'REPO_LOG': str(log), **extra}
    proc = subprocess.run(shell + [str(repo / 'scripts' / 'setup-assets.sh'), '--no-program'], env=env, capture_output=True, text=True)
    return proc, repo, tmp, log.read_text()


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
                'scalar/THIRD_PARTY_NOTICES'):
        assert (vendor / rel).exists(), rel
    assert 'url(./inter/' in (vendor / 'fonts' / 'inter.css').read_text()


@pytest.mark.parametrize('shell', _shells(), ids=lambda s: s[0])
def test_a_failed_download_leaves_nothing_behind(tmp_path, shell):
    proc, _repo, tmp, _log = _run(tmp_path, shell, FAIL_FETCH='monaco')
    assert proc.returncode != 0
    assert list(tmp.iterdir()) == []
