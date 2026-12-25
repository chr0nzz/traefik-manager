import os
import subprocess
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

TARGETS = ['tests', 'scripts', 'contract']

FATAL_CODES = (
    'F821',
    'F823',
    'F811',
    'F841',
)


def _run_ruff():
    proc = subprocess.run(
        [sys.executable, '-m', 'ruff', 'check', '--output-format', 'concise', *TARGETS],
        capture_output=True, text=True, cwd=ROOT)
    lines = [l for l in (proc.stdout + proc.stderr).splitlines()
             if l.strip() and 'All checks passed' not in l]
    return [l.replace(ROOT + os.sep, '') for l in lines]


def test_no_undefined_names():
    findings = _run_ruff()
    fatal = [f for f in findings if any(c in f for c in FATAL_CODES)]
    assert not fatal, (
        'ruff found name errors that only show at runtime:\n  '
        + '\n  '.join(fatal))


def test_lint_is_clean():
    findings = _run_ruff()
    assert not findings, (
        'ruff reported %d issue(s):\n  ' % len(findings) + '\n  '.join(findings))
