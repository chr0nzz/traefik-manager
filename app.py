import os
import stat
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
PROGRAM = os.path.join(HERE, 'traefik-manager')


def stop(text):
    print(f'Traefik Manager: {text}', file=sys.stderr, flush=True)
    raise SystemExit(3)


def start(name, *options):
    try:
        usable = stat.S_ISREG(os.lstat(PROGRAM).st_mode) and os.access(PROGRAM, os.X_OK)
    except OSError:
        usable = False
    if not usable:
        stop(f'the program {PROGRAM} is missing. Run: bash {HERE}/scripts/setup-assets.sh and start again')
    sys.stdout.flush()
    os.execve(PROGRAM, [name, *options], {**os.environ, 'TM_APP_DIR': HERE})


if 'reset-password' in sys.argv:
    start('flask', *sys.argv[sys.argv.index('reset-password'):])
elif __name__ == 'gunicorn.conf':
    start('gunicorn', *sys.argv[1:])
elif __name__ == '__main__':
    start('traefik-manager')
stop(f'version 2 is a program of its own. Start {PROGRAM}, or gunicorn with --config {HERE}/gunicorn.conf.py')
