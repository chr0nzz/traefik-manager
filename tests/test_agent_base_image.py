import re

from conftest import ROOT


def test_the_agent_runs_on_a_supported_alpine():
    stages = re.findall(r'^FROM alpine:(\d+)\.(\d+)', (ROOT / 'agent' / 'Dockerfile').read_text(), re.M)
    assert stages and all((int(major), int(minor)) >= (3, 25) for major, minor in stages), stages
