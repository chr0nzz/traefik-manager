import json
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]

from limits import parse_many  # noqa: E402

CASES = ['5 per minute', '30 per minute;200 per hour', '10/hour', '5 per 15 minutes', '1 PER Second', '3/2 days',
         ' 7 per month , 9 per years ', '2 per 0 minute', '5 per fortnight', 'per minute', '', '5 per minute;',
         '5 per minute|6 per hour', '5 per minute ; 6 per hours', '0 per minute', '5per minute', '5 /minute',
         '12345678901234567890 per second', 'x', '5 per minute:6 per hour', '1 per minute,']
out = []
for c in CASES:
    try:
        items = parse_many(c)
        out.append({'in': c, 'items': [[i.amount, i.multiples, i.GRANULARITY.name, i.key_for('1.2.3.4', 'scope'),
                                         i.get_expiry()] for i in items]})
    except Exception as e:
        out.append({'in': c, 'error': type(e).__name__})
text = json.dumps(out, indent=0) + '\n'
target = HERE / 'parse.json'
if '--check' in sys.argv:
    if not target.exists() or target.read_text() != text:
        sys.exit(f'{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}')
    sys.exit(0)
target.write_text(text)
