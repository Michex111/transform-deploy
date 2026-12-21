#!/usr/bin/env python3
"""Mark operations as served: remove the `planned` tag and `x-status: planned` from each operation in openapi.yaml,
and delete its 501 stub from internal/api/stubs_*.go (a stub file left empty is removed).

    python3 api/unplan.py getOrgUsage getPlatformLimits     (run from control-plane/)

Then write the handler, `make gen`, and in ../web `npm run gen:api && npm run docs:api`.
"""
import glob
import os
import re
import sys

SPEC = "api/openapi.yaml"


def unplan_spec(text, op):
    start = text.find(f"      operationId: {op}\n")
    if start < 0:
        sys.exit(f"{op}: no such operationId")
    # The operation's block runs to the next method key (4 spaces) or path (2 spaces).
    m = re.compile(r"^(    \w+:|  /)", re.M).search(text, start + 1)
    end = m.start() if m else len(text)
    # Its tags may come before the operationId line: start from the method key above it.
    head = text.rfind("\n    ", 0, start) + 1
    block = text[head:end]
    new = block.replace("      x-status: planned\n", "")
    new = new.replace("\n      - planned\n", "\n")
    new = re.sub(r"(tags: \[[^\]]*?), planned\]", r"\1]", new)
    if new == block:
        sys.exit(f"{op}: not marked planned")
    return text[:head] + new + text[end:]


def drop_stub(op):
    name = op[0].upper() + op[1:]
    pat = re.compile(r"\nfunc \(s \*Server\) " + name + r"\(.*?\n}\n", re.S)
    for f in glob.glob("internal/api/stubs_*.go"):
        src = open(f).read()
        out, n = pat.subn("", src)
        if n:
            if "func (s *Server)" not in out:
                os.remove(f)
            else:
                open(f, "w").write(out)
            return
    sys.exit(f"{op}: no stub found")


def main(ops):
    text = open(SPEC).read()
    for op in ops:
        text = unplan_spec(text, op)
        drop_stub(op)
    open(SPEC, "w").write(text)
    print("unplanned:", ", ".join(ops))


if __name__ == "__main__":
    main(sys.argv[1:])
