import importlib.util
import json
import os
import subprocess
import sys
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parent.parent
SCRIPT = ROOT / 'scripts' / 'audit-patched-yaml.py'
spec = importlib.util.spec_from_file_location('audit_patched_yaml', SCRIPT)
audit = importlib.util.module_from_spec(spec)
spec.loader.exec_module(audit)

PATCHES = 'Copy of `go.yaml.in/yaml/v3` v3.0.6 (MIT)\n'
GOMOD = 'module x\n\ngo 1.27.5\n\nrequire (\n\tgo.yaml.in/yaml/v3 v3.0.6\n)\n\nreplace go.yaml.in/yaml/v3 => ./third_party/goyaml\n'


def test_version_of_the_copy():
    assert audit.upstream(PATCHES, GOMOD) == 'v3.0.6'


@pytest.mark.parametrize('patches, gomod', [
    ('Copy of go-yaml\n', GOMOD),
    ('', GOMOD),
    (PATCHES.replace('v3.0.6', 'latest'), GOMOD),
    (PATCHES + 'and `go.yaml.in/yaml/v3` v3.0.7\n', GOMOD),
    (PATCHES.replace('v3.0.6', 'v3.0.7'), GOMOD),
    (PATCHES, GOMOD.replace('v3.0.6', 'v3.0.5')),
    (PATCHES, 'module x\n'),
])
def test_a_version_that_is_not_clear_fails(patches, gomod):
    with pytest.raises(SystemExit) as stop:
        audit.upstream(patches, gomod)
    assert stop.value.code not in (0, None)


@pytest.mark.parametrize('tidy, listed, found, ok', [
    (0, 'v3.0.6', 0, True),
    (1, 'v3.0.6', 0, False),
    (0, 'v3.0.5', 0, False),
    (0, None, 0, False),
    (0, 'v3.0.6', 3, False),
])
def test_the_check_fails_when_the_version_was_not_checked(tmp_path, tidy, listed, found, ok):
    version = audit.upstream((ROOT / 'third_party/goyaml/PATCHES.md').read_text(), (ROOT / 'go.mod').read_text())
    if listed == 'v3.0.6':
        listed = version
    modules = [{'path': 'audit'}] + ([{'path': audit.MODULE, 'version': listed}] if listed else [])
    answer = tmp_path / 'answer'
    answer.write_text('{"config": {}}\n' + json.dumps({'SBOM': {'modules': modules}}, indent=1) + '\n')
    for name, text in {'go': f'exit {tidy}', 'govulncheck': f'case "$*" in *json*) cat {answer};; *) exit {found};; esac'}.items():
        (tmp_path / name).write_text(f'#!/bin/sh\n{text}\n')
        (tmp_path / name).chmod(0o755)
    run = subprocess.run([sys.executable, '-I', str(SCRIPT)], env={'PATH': f'{tmp_path}:{os.environ["PATH"]}'}, capture_output=True, text=True)
    assert (run.returncode == 0) is ok, run.stdout + run.stderr


def test_the_workflow_runs_the_check():
    text = (ROOT / '.github' / 'workflows' / 'audit.yml').read_text()
    assert 'run: python3 -I scripts/audit-patched-yaml.py' in text
