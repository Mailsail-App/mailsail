#!/usr/bin/env python3
"""Writes golden.json: the expected subject and body of every corpus message.

Python's standard email package is an independent MIME implementation, so it
serves as the oracle for the open-source messages. Synthetic messages use the
values they were built from (synthetic/manifest.json). Where Python cannot
produce a trustworthy answer (it raises, or the result contains undecodable
bytes), the field is null and the Go test skips it; such fields are counted
and reported so the corpus stays meaningful.

overrides.json, if present, replaces individual answers after a person has
checked the message by hand; each entry carries a reason.

    python3 -I scripts/mailcorpus/golden.py internal/mail/mime/testdata/corpus
"""
import json
import os
import sys
from email import policy
from email.parser import BytesParser

ROOT = sys.argv[1]


def clean(s):
    if s is None:
        return None
    if any(0xD800 <= ord(c) <= 0xDFFF for c in s) or "�" in s:
        return None  # Python could not decode it either
    return s


def oracle(raw):
    out = {"subject": None, "body": None, "body_kind": None}
    try:
        msg = BytesParser(policy=policy.default).parsebytes(raw)
    except Exception:
        return out
    try:
        if msg["subject"] is not None:
            out["subject"] = clean(str(msg["subject"]))
        else:
            out["subject"] = ""
    except Exception:
        pass
    try:
        part = msg.get_body(preferencelist=("plain", "html"))
        if part is not None:
            out["body"] = clean(part.get_content())
            out["body_kind"] = "html" if part.get_content_type() == "text/html" else "plain"
    except Exception:
        pass
    return out


golden = {}
for source in sorted(os.listdir(ROOT)):
    d = os.path.join(ROOT, source)
    if not os.path.isdir(d):
        continue
    manifest = {}
    if os.path.exists(os.path.join(d, "manifest.json")):
        with open(os.path.join(d, "manifest.json"), encoding="utf-8") as f:
            manifest = json.load(f)
    for name in sorted(os.listdir(d)):
        if name.startswith(("LICENSE", "NOTICE", "MIME-TOOLS")) or name.endswith(".json"):
            continue
        key = f"{source}/{name}"
        if name in manifest:
            golden[key] = manifest[name]
            continue
        with open(os.path.join(d, name), "rb") as f:
            golden[key] = oracle(f.read())

overrides_path = os.path.join(ROOT, "overrides.json")
if os.path.exists(overrides_path):
    with open(overrides_path, encoding="utf-8") as f:
        for key, o in json.load(f).items():
            for field in ("subject", "body", "body_kind"):
                if field in o:
                    golden[key][field] = o[field]

with open(os.path.join(ROOT, "golden.json"), "w", encoding="utf-8") as f:
    json.dump(golden, f, ensure_ascii=False, indent=1, sort_keys=True)

subjects = sum(1 for g in golden.values() if g["subject"] is not None)
bodies = sum(1 for g in golden.values() if g["body"] is not None)
print(f"{len(golden)} messages; {subjects} subjects and {bodies} bodies with a known answer")
