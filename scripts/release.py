#!/usr/bin/env python3
"""Mailsail's release tool: versions and release notes for every platform.

The server, the Mac app and the phone apps each have their own version:

  server   VERSION                              tag vX.Y.Z      notes docs/releases/vX.Y.Z.md
  mac      apps/macos/project.yml               tag mac-vX.Y.Z  notes docs/releases/mac/X.Y.Z.json
  ios      apps/ios/project.yml                 tag ios-vX.Y.Z  notes docs/releases/ios/X.Y.Z.json
  android  apps/android/app/build.gradle.kts    tag android-vX.Y.Z notes docs/releases/android/X.Y.Z.json

While changes land on dev, add a line for each to docs/releases/next.md,
starting with the platforms it concerns: "- [mac, ios] Faster search."
Lines without a tag are the server's (and the web app's).

  scripts/release.py status                   what each platform has unreleased
  scripts/release.py new mac 1.1.0            set the version, start its notes from next.md
  scripts/release.py check [mac 1.1.0]        notes complete in every language, within store limits
  scripts/release.py notes mac 1.1.0 --format markdown|sparkle|play|appstore

An app's notes file lists short, user-facing lines in each language the
apps speak; `new` fills in English from next.md and leaves the rest for
translation (by hand or by Claude), and `check` refuses to release until
every language is there. Pushing to main publishes a platform whose
version has no tag yet (see .github/workflows/release.yml and
mac-release.yml).
"""
import argparse
import json
import pathlib
import re
import subprocess
import sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
RELEASES = ROOT / "docs/releases"
NEXT = RELEASES / "next.md"

# The languages the apps speak, as the apps name them.
LANGS = ["en", "de", "es", "fr", "it", "ja", "ko", "pt-BR", "ru", "tr", "zh-Hans", "zh-Hant"]
# The same languages as Google Play and App Store Connect name them.
PLAY = {"en": "en-US", "de": "de-DE", "es": "es-ES", "fr": "fr-FR", "it": "it-IT", "ja": "ja-JP", "ko": "ko-KR",
        "pt-BR": "pt-BR", "ru": "ru-RU", "tr": "tr-TR", "zh-Hans": "zh-CN", "zh-Hant": "zh-TW"}
APPSTORE = {"en": "en-US", "de": "de-DE", "es": "es-ES", "fr": "fr-FR", "it": "it", "ja": "ja", "ko": "ko",
            "pt-BR": "pt-BR", "ru": "ru", "tr": "tr", "zh-Hans": "zh-Hans", "zh-Hant": "zh-Hant"}
# What each store takes for "What's new", in characters.
LIMITS = {"android": 500, "ios": 4000, "mac": 4000}

APPLE = ["apps/AppleShared", "apps/MailsailKit"]
PLATFORMS = {
    "server": {"file": "VERSION", "tag": "v", "paths": ["cmd", "internal", "migrations", "web", "deploy", "Dockerfile", "go.mod"]},
    "mac": {"file": "apps/macos/project.yml", "tag": "mac-v", "paths": ["apps/macos", *APPLE]},
    "ios": {"file": "apps/ios/project.yml", "tag": "ios-v", "paths": ["apps/ios", *APPLE]},
    "android": {"file": "apps/android/app/build.gradle.kts", "tag": "android-v", "paths": ["apps/android"]},
}
VERSION_RE = {
    "server": re.compile(r"^(\s*)(\d+\.\d+\.\d+)(\s*)$", re.M),
    "mac": re.compile(r'^(\s*MARKETING_VERSION:\s*")([^"]+)(")', re.M),
    "ios": re.compile(r'^(\s*MARKETING_VERSION:\s*")([^"]+)(")', re.M),
    "android": re.compile(r'^(\s*versionName\s*=\s*")([^"]+)(")', re.M),
}
SEMVER = re.compile(r"^\d+\.\d+\.\d+$")


def git(*args):
    return subprocess.run(["git", *args], cwd=ROOT, capture_output=True, text=True).stdout.strip()


def version(platform):
    text = (ROOT / PLATFORMS[platform]["file"]).read_text()
    m = VERSION_RE[platform].search(text)
    if not m:
        sys.exit(f"no version in {PLATFORMS[platform]['file']}")
    return m.group(2)


def set_version(platform, v):
    path = ROOT / PLATFORMS[platform]["file"]
    text, n = VERSION_RE[platform].subn(lambda m: m.group(1) + v + m.group(3), path.read_text(), count=1)
    if n != 1:
        sys.exit(f"no version in {path}")
    path.write_text(text)


def tag(platform, v):
    return PLATFORMS[platform]["tag"] + v


def notes_path(platform, v):
    if platform == "server":
        return RELEASES / f"v{v}.md"
    return RELEASES / platform / f"{v}.json"


def load(platform, v):
    p = notes_path(platform, v)
    if not p.exists():
        sys.exit(f"{p.relative_to(ROOT)} is missing: run scripts/release.py new {platform} {v}")
    return json.loads(p.read_text())


def next_lines():
    """next.md's change lines as (platforms, text)."""
    out = []
    if not NEXT.exists():
        return out
    for line in NEXT.read_text().splitlines():
        m = re.match(r"^- (?:\[([a-z, ]+)\]\s*)?(.+)$", line)
        if m:
            tags = {t.strip() for t in (m.group(1) or "server").split(",")}
            out.append((tags, m.group(2).strip()))
    return out


def unreleased(platform):
    """Commits on HEAD since the platform's last release that touch it."""
    v = version(platform)
    t = tag(platform, v)
    if git("tag", "-l", t):
        since = t
    else:
        # Not released yet: since the newest release of this platform.
        tags = git("tag", "-l", PLATFORMS[platform]["tag"] + "*", "--sort=-v:refname").splitlines()
        tags = [x for x in tags if SEMVER.match(x[len(PLATFORMS[platform]["tag"]):])]
        since = tags[0] if tags else ""
    rng = [f"{since}..HEAD"] if since else ["HEAD"]
    log = git("log", "--format=%h %s", *rng, "--", *PLATFORMS[platform]["paths"])
    return since, [line for line in log.splitlines() if line]


def problems(platform, v):
    """What stops these notes from being released."""
    if platform == "server":
        return [] if notes_path(platform, v).exists() else [f"{notes_path(platform, v).relative_to(ROOT)} is missing"]
    p = notes_path(platform, v)
    if not p.exists():
        return [f"{p.relative_to(ROOT)} is missing"]
    doc = json.loads(p.read_text())
    errs = []
    if doc.get("version") != v:
        errs.append(f"{p.name}: version is {doc.get('version')!r}, not {v}")
    notes = doc.get("notes", {})
    for lang in LANGS:
        lines = notes.get(lang) or []
        if not lines or not all(isinstance(x, str) and x.strip() for x in lines):
            errs.append(f"{p.name}: no {lang} notes")
            continue
        n = len(render(lines, "plain"))
        if n > LIMITS[platform]:
            errs.append(f"{p.name}: {lang} is {n} characters; the store takes {LIMITS[platform]}")
        if len(lines) != len(notes.get("en") or []):
            errs.append(f"{p.name}: {lang} has {len(lines)} lines, English {len(notes.get('en') or [])}")
    for lang in notes:
        if lang not in LANGS:
            errs.append(f"{p.name}: unknown language {lang}")
    return errs


def render(lines, fmt):
    if fmt == "markdown":
        return "\n".join("- " + x for x in lines)
    return "\n".join("• " + x for x in lines)


def cmd_status(_):
    for platform in PLATFORMS:
        v = version(platform)
        released = bool(git("tag", "-l", tag(platform, v)))
        since, commits = unreleased(platform)
        state = "released" if released else "not released"
        print(f"{platform:8} {v:10} {tag(platform, v):18} {state}")
        if not released:
            errs = problems(platform, v)
            print("         notes: " + ("ready" if not errs else "; ".join(errs[:3]) + (" …" if len(errs) > 3 else "")))
        if commits:
            print(f"         {len(commits)} change(s) since {since or 'the start'}:")
            for c in commits[:8]:
                print("           " + c)
            if len(commits) > 8:
                print(f"           … and {len(commits) - 8} more")
        pending = [t for tags, t in next_lines() if platform in tags]
        if pending:
            print(f"         next.md: {len(pending)} line(s) for {platform}")


def cmd_new(a):
    platform, v = a.platform, a.version
    if platform == "server":
        sys.exit("the server's notes are docs/releases/vX.Y.Z.md, written from next.md by hand")
    if not SEMVER.match(v):
        sys.exit(f"{v}: use X.Y.Z")
    if git("tag", "-l", tag(platform, v)):
        sys.exit(f"{tag(platform, v)} is already released")
    set_version(platform, v)
    p = notes_path(platform, v)
    if p.exists():
        print(f"{p.relative_to(ROOT)} exists; kept it")
    else:
        lines = [t for tags, t in next_lines() if platform in tags]
        doc = {"version": v, "notes": {lang: (lines if lang == "en" else []) for lang in LANGS}}
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(json.dumps(doc, ensure_ascii=False, indent=2) + "\n")
        print(f"wrote {p.relative_to(ROOT)} with {len(lines)} English line(s) from next.md")
        # The app's lines move into its notes; lines for other platforms stay.
        if lines and NEXT.exists():
            kept = []
            for line in NEXT.read_text().splitlines():
                m = re.match(r"^- \[([a-z, ]+)\]\s*(.+)$", line)
                if m:
                    tags = {t.strip() for t in m.group(1).split(",")}
                    if platform in tags:
                        tags.discard(platform)
                        if not tags:
                            continue
                        line = f"- [{', '.join(sorted(tags))}] {m.group(2)}"
                kept.append(line)
            NEXT.write_text("\n".join(kept) + "\n")
    print(f"{platform} is now {v}. Translate the notes, then: scripts/release.py check {platform} {v}")


def cmd_check(a):
    if a.platform:
        targets = [(a.platform, a.version or version(a.platform))]
    else:
        # Every platform whose current version is not released yet.
        targets = [(p, version(p)) for p in PLATFORMS if not git("tag", "-l", tag(p, version(p)))]
    bad = False
    for platform, v in targets:
        errs = problems(platform, v)
        print(f"{platform} {v}: " + ("ready" if not errs else f"{len(errs)} problem(s)"))
        for e in errs:
            print("  " + e)
        bad |= bool(errs)
    sys.exit(1 if bad else 0)


def cmd_notes(a):
    if a.platform == "server":
        sys.exit("the server's notes are docs/releases/vX.Y.Z.md")
    notes = load(a.platform, a.version)["notes"]
    if a.format == "markdown":
        # The GitHub release page: English, then each other language.
        names = {"en": "English", "de": "Deutsch", "es": "Español", "fr": "Français", "it": "Italiano", "ja": "日本語",
                 "ko": "한국어", "pt-BR": "Português (Brasil)", "ru": "Русский", "tr": "Türkçe", "zh-Hans": "简体中文",
                 "zh-Hant": "繁體中文"}
        out = [render(notes["en"], "markdown")]
        rest = [lang for lang in LANGS if lang != "en" and notes.get(lang)]
        if rest:
            out.append("\n<details><summary>Other languages</summary>\n")
            for lang in rest:
                out.append(f"**{names[lang]}**\n\n{render(notes[lang], 'markdown')}\n")
            out.append("</details>")
        print("\n".join(out))
    elif a.format == "sparkle":
        print(json.dumps({lang: render(notes[lang], "markdown") for lang in LANGS if notes.get(lang)}, ensure_ascii=False))
    elif a.format == "play":
        print(json.dumps([{"language": PLAY[lang], "text": render(notes[lang], "plain")} for lang in LANGS if notes.get(lang)],
                         ensure_ascii=False, indent=1))
    elif a.format == "appstore":
        for lang in LANGS:
            if notes.get(lang):
                print(f"== {APPSTORE[lang]}\n{render(notes[lang], 'plain')}\n")


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = ap.add_subparsers(dest="cmd", required=True)
    sub.add_parser("status", help="what each platform has unreleased").set_defaults(f=cmd_status)
    n = sub.add_parser("new", help="set a platform's next version and start its notes")
    n.add_argument("platform", choices=[p for p in PLATFORMS if p != "server"])
    n.add_argument("version")
    n.set_defaults(f=cmd_new)
    c = sub.add_parser("check", help="notes complete in every language")
    c.add_argument("platform", nargs="?", choices=list(PLATFORMS))
    c.add_argument("version", nargs="?")
    c.set_defaults(f=cmd_check)
    o = sub.add_parser("notes", help="print notes for a store or the update feed")
    o.add_argument("platform", choices=[p for p in PLATFORMS if p != "server"])
    o.add_argument("version")
    o.add_argument("--format", choices=["markdown", "sparkle", "play", "appstore"], default="markdown")
    o.set_defaults(f=cmd_notes)
    a = ap.parse_args()
    a.f(a)


if __name__ == "__main__":
    main()
