#!/usr/bin/env python3
"""Upload a release bundle to a Google Play track, or ask Play for the next version code.

    PLAY_KEY=key.json python3 play/upload.py <app-release.aab> [--track internal]
        [--status completed|draft|inProgress] [--fraction 0.1] [--notes notes.txt]
    PLAY_KEY=key.json python3 play/upload.py --next-version-code

--track: internal (default), alpha (closed testing), beta (open testing) or production.
--status inProgress with --fraction is a staged rollout. --notes is the
"What's new" text: a .txt file is en-US; a .json file is a list of
{"language", "text"}, as `scripts/release.py notes android X.Y.Z --format play`
prints (500 characters at most in each language).

The app must already exist in Play Console: the API cannot create it. An app
whose first release has not been reviewed yet only takes draft releases; the
script falls back to draft and says so, and the release is then rolled out
from Play Console.
"""
import argparse, json, pathlib, sys

sys.path.insert(0, str(pathlib.Path(__file__).parent))
from play import ApiError, Edit, call, token  # noqa: E402


def next_version_code(tok):
    with Edit(tok) as e:
        codes = [b["versionCode"] for b in call(tok, "GET", f"{e.api}/bundles").get("bundles", [])]
        for t in call(tok, "GET", f"{e.api}/tracks").get("tracks", []):
            for r in t.get("releases", []):
                codes += [int(c) for c in r.get("versionCodes", [])]
        call(tok, "DELETE", e.api)
    return max(codes, default=0) + 1


def upload(tok, bundle, track, status, fraction, notes):
    data = pathlib.Path(bundle).read_bytes()
    release = {"status": status}
    if fraction:
        release["userFraction"] = fraction
    if notes:
        raw = pathlib.Path(notes).read_text().strip()
        texts = json.loads(raw) if notes.endswith(".json") else [{"language": "en-US", "text": raw}]
        for t in texts:
            if len(t["text"]) > 500:
                sys.exit(f"{notes}: {t['language']} is {len(t['text'])} characters; Play takes 500")
        release["releaseNotes"] = texts
    with Edit(tok) as e:
        print(f"uploading {bundle} ({len(data) / 1024 / 1024:.1f} MB)...")
        vc = call(tok, "POST", f"{e.upload}/bundles?uploadType=media", data, "application/octet-stream")["versionCode"]
        for attempt in (status, "draft"):
            rel = dict(release, status=attempt, versionCodes=[str(vc)])
            if attempt == "draft":
                rel.pop("userFraction", None)
            call(tok, "PUT", f"{e.api}/tracks/{track}", {"track": track, "releases": [rel]})
            try:
                e.commit()
                print(f"versionCode {vc} -> {track} ({attempt}), committed")
                return
            except ApiError as err:
                if attempt == "draft" or "draft" not in str(err).lower():
                    raise
                print("the app's first release is not out yet, so Play only takes a draft; retrying as draft")


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("bundle", nargs="?")
    ap.add_argument("--track", default="internal")
    ap.add_argument("--status", default="completed", choices=["completed", "draft", "inProgress", "halted"])
    ap.add_argument("--fraction", type=float)
    ap.add_argument("--notes")
    ap.add_argument("--next-version-code", action="store_true")
    a = ap.parse_args()
    if a.next_version_code:
        print(next_version_code(token()))
        return
    if not a.bundle:
        ap.error("give the .aab to upload")
    if a.status == "inProgress" and not a.fraction:
        ap.error("--status inProgress needs --fraction")
    upload(token(), a.bundle, a.track, a.status, a.fraction, a.notes)


if __name__ == "__main__":
    try:
        main()
    except ApiError as e:
        sys.exit(str(e))
