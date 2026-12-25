import shutil

import pytest


pytestmark = pytest.mark.skipif(
    shutil.which('git') is None, reason='git binary not available')


def test_no_test_ever_touches_the_real_global_gitconfig():
    import os
    src = open(os.path.abspath(__file__), encoding='utf-8').read()
    body = src.split('def test_no_test_ever_touches_the_real_global_gitconfig')[0]
    assert "'--global'" not in body and '"--global"' not in body, (
        'a --global git config write lands in the developer\'s real ~/.gitconfig and '
        'silently changes the author of every commit they make afterwards')
