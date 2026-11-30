#!/usr/bin/env python3
"""Extract the ordered REALITY catalog from a pinned sb-install defaults.sh."""
import argparse
import json
import re
from pathlib import Path
from urllib.request import urlopen

REVISION = "5ace1430f44c3be14e522040647333d12ea39a8d"
SOURCE = f"https://raw.githubusercontent.com/Jonathan143/sb-install/{REVISION}/lib/defaults.sh"
DEST = Path(__file__).resolve().parents[1] / "protocol/v1/reality-catalog.json"
parser = argparse.ArgumentParser()
parser.add_argument("--check", action="store_true")
args = parser.parse_args()
with urlopen(SOURCE, timeout=15) as response:
    script = response.read().decode()
block = re.search(r"^SNI_CATALOG=\(\n(.*?)^\)$", script, re.M | re.S)
if not block:
    raise SystemExit("missing upstream SNI_CATALOG")
entries = []
for line in block[1].splitlines():
    match = re.fullmatch(r"\s*'([a-z0-9.-]+)\|([^'|]+)'\s*", line)
    if not match:
        raise SystemExit("invalid upstream catalog entry")
    entries.append(dict(domain=match[1], category=match[2]))
if not entries or len(entries) != len({entry["domain"] for entry in entries}):
    raise SystemExit("empty or duplicate upstream catalog")
data = json.dumps(entries, ensure_ascii=False, indent=2) + "\n"
if args.check:
    if DEST.read_text() != data:
        raise SystemExit("REALITY catalog drift")
else:
    DEST.write_text(data)
