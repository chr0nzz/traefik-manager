import os




def test_persian_is_shipped():
    with open(os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), 'locale', 'LINGUAS'), encoding='utf-8') as fh:
        assert 'fa' in fh.read().split()
