#!/usr/bin/env python3
"""Push the Play store listing in play/listing/ through the Publishing API, in one edit.

    PLAY_KEY=key.json python3 play/listing.py          # upload
    python3 play/listing.py --check                    # only check lengths and images, offline

- details.json: default language, contact e-mail and website (shown on the store page).
- <lang>.json (Play's language codes: en-US, zh-CN, ja-JP, ...): title (30 characters),
  shortDescription (80) and fullDescription (4000). en-US is the default language.
- icon.png (512x512) and feature-graphic.png (1024x500): the same for every language.
- phone/*.png: phone screenshots for every language, in file-name order (2 to 8);
  <lang>/phone/*.png, if present, replaces them for that language.

Images of a kind that has files here are replaced; kinds with no files are left as
they are on Play.
"""
import json, pathlib, struct, sys

sys.path.insert(0, str(pathlib.Path(__file__).parent))
from play import ApiError, Edit, call, token  # noqa: E402

HERE = pathlib.Path(__file__).parent / "listing"
LIMITS = {"title": 30, "shortDescription": 80, "fullDescription": 4000}


def png_size(f):
    head = f.read_bytes()[:24]
    if head[:8] != b"\x89PNG\r\n\x1a\n":
        sys.exit(f"{f}: not a PNG")
    return struct.unpack(">II", head[16:24])


def plan():
    """Every language with its text and images, checked against Play's limits."""
    shared = sorted((HERE / "phone").glob("*.png"))
    out, bad = [], []
    for spec in sorted(HERE.glob("*.json")):
        if spec.stem in ("captions", "details"):
            continue
        text = json.loads(spec.read_text())
        for k, n in LIMITS.items():
            if not text.get(k):
                bad.append(f"{spec.name}: {k} is missing")
            elif len(text[k]) > n:
                bad.append(f"{spec.name}: {k} is {len(text[k])} characters; Play takes {n}")
        phone = sorted((HERE / spec.stem / "phone").glob("*.png")) or shared
        if phone and not 2 <= len(phone) <= 8:
            bad.append(f"{spec.stem}: {len(phone)} phone screenshots; Play takes 2 to 8")
        out.append((spec.stem, text, phone))
    for name, want in (("icon.png", (512, 512)), ("feature-graphic.png", (1024, 500))):
        if (HERE / name).exists() and png_size(HERE / name) != want:
            bad.append(f"{name}: {png_size(HERE / name)}, should be {want}")
    for _, _, phone in out:
        for f in phone:
            w, h = png_size(f)
            if not (320 <= min(w, h) and max(w, h) <= 3840 and max(w, h) <= 2 * min(w, h)):
                bad.append(f"{f.relative_to(HERE)}: {w}x{h} is outside Play's screenshot sizes")
    if bad:
        sys.exit("\n".join(sorted(set(bad))))
    return out


def put_images(tok, e, lang, kind, files):
    files = [f for f in files if f.exists()]
    if not files:
        return
    call(tok, "DELETE", f"{e.api}/listings/{lang}/{kind}")
    for f in files:
        call(tok, "POST", f"{e.upload}/listings/{lang}/{kind}?uploadType=media", f.read_bytes(), "image/png")
    print(f"  {kind}: {len(files)}")


def main():
    langs = plan()
    if "--check" in sys.argv:
        for lang, text, phone in langs:
            print(f"{lang}: {text['title']!r}, {len(text['fullDescription'])} characters, {len(phone)} screenshots")
        return
    tok = token()
    with Edit(tok) as e:
        call(tok, "PATCH", f"{e.api}/details", json.loads((HERE / "details.json").read_text()))
        for lang, text, phone in langs:
            call(tok, "PUT", f"{e.api}/listings/{lang}", {"language": lang, **text})
            print(lang)
            put_images(tok, e, lang, "icon", [HERE / "icon.png"])
            put_images(tok, e, lang, "featureGraphic", [HERE / "feature-graphic.png"])
            put_images(tok, e, lang, "phoneScreenshots", phone)
        e.commit()
        print("committed")


if __name__ == "__main__":
    try:
        main()
    except ApiError as err:
        sys.exit(str(err))
