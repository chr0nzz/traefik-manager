



def test_agent_compose_does_not_use_masked_urls():
    import pathlib
    js = (pathlib.Path(__file__).resolve().parent.parent / 'static/js/settings-modal.js').read_text()
    body = js[js.index('function agentCfgChanged()'):]
    for field in ('agCfgTraefikUrl', 'agCfgCsUrl', 'agCfgGitRepo'):
        line = next(ln for ln in body.splitlines() if f"getElementById('{field}')" in ln)
        assert '_composeUrl(' in line, line
