#!/usr/bin/env python3
"""Print what the checks observed: summary.py [width] <run> [<run> ...]   (default: every run)."""
import json
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
arguments = sys.argv[1:]
width = int(arguments.pop(0)) if arguments and arguments[0].isdigit() else 400
names = arguments or sorted(os.listdir(os.path.join(HERE, "runs")))
for name in names:
    path = os.path.join(HERE, "runs", name, "result.json")
    if not os.path.exists(path):
        print(f"== {name}: no result")
        continue
    with open(path) as handle:
        result = json.load(handle)
    print(f"== {name} ({result.get('program')}); other hosts asked: "
          f"{sorted({row['target'] for row in result.get('other_hosts_asked') or []})}")
    for key, value in result["observations"].items():
        print(f"  {key}: {json.dumps(value, ensure_ascii=False)[:width]}")
