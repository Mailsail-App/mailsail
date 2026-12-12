#!/usr/bin/env python3
"""Turns raw emulator captures into Play phone screenshots (1080x1920) with a headline and caption.

    python3 apps/android/play/make_screenshots.py apps/android/play/raw

<raw-dir>/<lang>/01-inbox.png ... are full 1080x2400 screen captures (play/capture_screens.py).
Writes play/listing/<lang>/phone/*.png; the text comes from play/listing/captions.json,
one [headline, caption] per screen. Needs Pillow and the macOS system fonts.
"""
import json, pathlib, sys
from PIL import Image, ImageDraw, ImageFont

HERE = pathlib.Path(__file__).parent / "listing"
W, H = 1080, 1920
BLUE, WHITE, PALE, EDGE = "#2563EB", "#FFFFFF", "#DBEAFE", "#1D4ED8"
NAMES = ["01-inbox", "02-message", "03-mailboxes", "04-compose"]
F = "/System/Library/Fonts/"
LATIN = (F + "Supplemental/Arial Bold.ttf", 0, F + "Supplemental/Arial.ttf", 0)
FONTS = {  # (bold file, index, regular file, index); Arial covers Cyrillic and Turkish
    "zh-CN": (F + "Hiragino Sans GB.ttc", 2, F + "Hiragino Sans GB.ttc", 0),
    "zh-TW": (F + "STHeiti Medium.ttc", 0, F + "STHeiti Light.ttc", 0),
    "ja-JP": (F + "ヒラギノ角ゴシック W6.ttc", 0, F + "ヒラギノ角ゴシック W3.ttc", 0),
    "ko-KR": (F + "AppleSDGothicNeo.ttc", 6, F + "AppleSDGothicNeo.ttc", 0),
}
PAD, CARD_W, CARD_TOP, RADIUS = 80, 840, 430, 56


def wrap(draw, text, font, width, cjk):
    words, lines, cur = (list(text) if cjk else text.split(" ")), [], ""
    for w in words:
        trial = (cur + w) if cjk else f"{cur} {w}".strip()
        if draw.textlength(trial, font=font) <= width or not cur:
            cur = trial
        else:
            lines.append(cur)
            cur = w
    lines.append(cur)
    return lines


def compose(raw, head, sub, lang):
    cjk = lang[:2] in ("zh", "ja", "ko") and lang != "ko-KR"   # Korean wraps at spaces
    bold, bi, reg, ri = FONTS.get(lang, LATIN)
    img = Image.new("RGB", (W, H), BLUE)
    d = ImageDraw.Draw(img)

    size = 76
    while True:
        hf = ImageFont.truetype(bold, size, index=bi)
        lines = wrap(d, head, hf, W - 2 * PAD, cjk)
        if len(lines) <= 2 or size <= 52:
            break
        size -= 4
    y = 110
    for line in lines:
        d.text((W // 2, y), line, font=hf, fill=WHITE, anchor="ma")
        y += int(size * 1.25)
    sf = ImageFont.truetype(reg, 38, index=ri)
    y += 14
    for line in wrap(d, sub, sf, W - 2 * PAD, cjk):
        d.text((W // 2, y), line, font=sf, fill=PALE, anchor="ma")
        y += 52

    shot = Image.open(raw).convert("RGB")
    shot = shot.resize((CARD_W, round(shot.height * CARD_W / shot.width)), Image.LANCZOS)
    top = max(CARD_TOP, y + 56)
    x0 = (W - CARD_W) // 2
    frame = 14
    d.rounded_rectangle([x0 - frame, top - frame, x0 + CARD_W + frame, H + RADIUS], RADIUS + frame, fill=EDGE)
    mask = Image.new("L", (CARD_W, H - top), 0)
    ImageDraw.Draw(mask).rounded_rectangle([0, 0, CARD_W, H - top + RADIUS], RADIUS, fill=255)
    img.paste(shot.crop((0, 0, CARD_W, H - top)), (x0, top), mask)
    return img


def main():
    raw_dir = pathlib.Path(sys.argv[1])
    captions = json.loads((HERE / "captions.json").read_text())
    for lang, caps in captions.items():
        if not (raw_dir / lang).is_dir():
            continue
        out = HERE / lang / "phone"
        out.mkdir(parents=True, exist_ok=True)
        for name, (head, sub) in zip(NAMES, caps):
            compose(raw_dir / lang / f"{name}.png", head, sub, lang).save(out / f"{name}.png", optimize=True)
        print(lang, len(caps))


if __name__ == "__main__":
    main()
