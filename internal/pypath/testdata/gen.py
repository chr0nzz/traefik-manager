import json
import os
import shutil
import sys
import tempfile

OUT = os.path.join(os.path.dirname(os.path.abspath(__file__)), 'vectors.json')

TREE = [
    ('dir', 'a'), ('dir', 'a/b'), ('file', 'a/b/f.yml'), ('dir', 'c'),
    ('link', 'c/rel', '../a/b'), ('link', 'c/abs', '<R>/a'), ('link', 'c/chain', 'rel'),
    ('link', 'c/file', '../a/b/f.yml'), ('link', 'c/dangling', 'nowhere/x'), ('link', 'c/loop1', 'loop2'),
    ('link', 'c/loop2', 'loop1'), ('link', 'c/self', 'self'), ('link', 'c/dots', './../a/./b/../b'),
    ('link', 'c/up', '..'), ('link', 'c/root', '/'), ('link', 'c/trail', '../a/b/'),
]

QUERIES = [
    'a', 'a/b/f.yml', 'a//b///f.yml', 'a/./b/../b/f.yml', 'c/rel', 'c/rel/f.yml', 'c/abs/b/f.yml', 'c/chain/f.yml',
    'c/file', 'c/file/x', 'c/dangling', 'c/dangling/y', 'c/loop1', 'c/loop1/z', 'c/self', 'c/self/q', 'c/dots/f.yml',
    'c/up/a', 'c/up/c/rel/..', 'c/rel/..', 'c/root', 'c/trail/f.yml', 'missing/x/../y', 'c/../c/rel',
    'a/b/f.yml/..', 'c/rel/../../a',
]


def build(root):
    for kind, path, *target in TREE:
        p = os.path.join(root, path)
        if kind == 'dir':
            os.mkdir(p)
        elif kind == 'file':
            open(p, 'w').close()
        else:
            os.symlink(target[0].replace('<R>', root), p)


def main():
    root = os.path.realpath(tempfile.mkdtemp())
    try:
        build(root)
        out = []
        for q in QUERIES:
            got = os.path.realpath(root + '/' + q)
            out.append({'query': q, 'want': got.replace(root, '<R>', 1) if got.startswith(root) else got})
    finally:
        shutil.rmtree(root)
    text = json.dumps({'tree': TREE, 'cases': out}, indent=1) + '\n'
    if '--check' in sys.argv:
        with open(OUT) as f:
            sys.exit(0 if f.read() == text else 1)
    with open(OUT, 'w') as f:
        f.write(text)


main()
