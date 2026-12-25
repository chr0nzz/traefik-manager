import json
import mimetypes
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
target = HERE.parent / "types.json"
db = mimetypes.MimeTypes()
CHARSET = {"application/ecmascript", "application/javascript", "application/sql", "application/xml", "application/xml-dtd",
           "application/xml-external-parsed-entity"}


def header(name):
    return name + "; charset=utf-8" if name.startswith("text/") or name in CHARSET or name.endswith("+xml") else name


table = {"types": {ext: header(kind) for ext, kind in sorted(db.types_map[True].items())}}
text = json.dumps(table, indent=1) + "\n"
if sys.version_info[:2] != (3, 11):
    if "--check" in sys.argv:
        print(f"types.json is made with Python 3.11, the version in the image. Not checked with {sys.version.split()[0]}")
        sys.exit(0)
    sys.exit("run it with Python 3.11, the version in the image")
if "--check" in sys.argv:
    if not target.exists() or target.read_text() != text:
        sys.exit("internal/assets/types.json is out of date: run python -I internal/assets/testdata/types_gen.py")
    sys.exit(0)
if "--print" in sys.argv:
    print(text, end="")
else:
    target.write_text(text)
