

def test_the_mobile_docs_describe_the_real_behaviour():
    import os
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    with open(os.path.join(root, 'docs', 'mobile.md'), encoding='utf-8') as fh:
        doc = fh.read()
    assert 'Without built-in auth, the `/api/*` route has no protection' not in doc, \
        'that is false whenever oidc is the login method'
    assert 'accepted in every mode' in doc
