"""Writes a String Catalog (.xcstrings) from a {english: chinese} table.

Usage: python3 -I strings.py table.json out.xcstrings
"""
import json
import sys

table = json.load(open(sys.argv[1]))
catalog = {"sourceLanguage": "en", "version": "1.0", "strings": {}}
for en, zh in sorted(table.items()):
    catalog["strings"][en] = {"localizations": {
        "en": {"stringUnit": {"state": "translated", "value": en}},
        "zh-Hans": {"stringUnit": {"state": "translated", "value": zh}},
    }}
with open(sys.argv[2], "w") as f:
    json.dump(catalog, f, ensure_ascii=False, indent=2, sort_keys=True)
    f.write("\n")
