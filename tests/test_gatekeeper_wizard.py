import json
import os
import re
import shutil
import subprocess

import pytest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def _read(*parts):
    with open(os.path.join(ROOT, *parts), encoding='utf-8') as fh:
        return fh.read()


def _address(values):
    node = shutil.which('node')
    if not node:
        pytest.skip('node is not installed')
    src = _read('static', 'js', 'middlewares.js')
    fn = re.search(r'function buildYamlFromWizard\(.*?\n\}', src, re.S).group(0)
    stub = '''
const values = %s;
const els = {mwTemplate: {value: 'forwardAuthGatekeeper'}, middlewareContent: {value: ''}};
for (const [k, v] of Object.entries(values)) els[k] = {value: v};
const document = {getElementById: id => els[id] || null};
const _wizardTemplates = new Set(['forwardAuthGatekeeper']);
const _wizKeyMap = {};
let _mwMonacoEditor = null;
%s
buildYamlFromWizard();
console.log(els.middlewareContent.value);
''' % (json.dumps(values), fn)
    out = subprocess.run([node, '-e', stub], capture_output=True, text=True)
    assert out.returncode == 0, out.stderr
    return re.search(r'address: "(.*)"', out.stdout).group(1)


def test_a_rule_is_added_to_the_verify_url():
    assert _address({'wizGkUrl': 'https://auth.example.com/', 'wizGkRule': 'admin'}) \
        == 'https://auth.example.com/auth/verify?rule=admin'


def test_no_rule_adds_no_parameter():
    assert _address({'wizGkUrl': 'https://auth.example.com'}) == 'https://auth.example.com/auth/verify'


def test_the_form_has_the_field_and_names_the_version_it_needs():
    html = _read('internal/pages/templates', 'modals', 'mw_modal.html')
    form = html[html.index('id="mwWiz-forwardAuthGatekeeper"'):]
    form = form[:form.index('id="mwWiz-', 1)]
    assert 'id="wizGkRule"' in form
    assert '?rule=name' in form
    assert 'v1.0.2' in form
    assert 'policy=' not in form
