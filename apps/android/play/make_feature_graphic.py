#!/usr/bin/env python3
"""Draws play/listing/feature-graphic.png (1024x500): the app icon's sail and the name. Needs Pillow.

    python3 apps/android/play/make_feature_graphic.py
"""
import pathlib
from PIL import Image, ImageDraw, ImageFont

OUT = pathlib.Path(__file__).parent / "listing" / "feature-graphic.png"
W, H, S = 1024, 500, 3                     # drawn at 3x, then scaled down
BLUE, PALE, WHITE, MUTED = "#2563EB", "#BFDBFE", "#FFFFFF", "#DBEAFE"
BOLD = "/System/Library/Fonts/Supplemental/Arial Bold.ttf"
REG = "/System/Library/Fonts/Supplemental/Arial.ttf"


def quad(p0, c, p1, n=40):
    return [((1 - t) ** 2 * p0[0] + 2 * (1 - t) * t * c[0] + t * t * p1[0],
             (1 - t) ** 2 * p0[1] + 2 * (1 - t) * t * c[1] + t * t * p1[1]) for t in (i / n for i in range(n + 1))]


img = Image.new("RGB", (W * S, H * S), BLUE)
d = ImageDraw.Draw(img)

# The icon's sail (its 120-unit grid), large on the right.
unit, ox, oy = 4.0 * S, 610 * S, 4 * S
def at(pts): return [(ox + x * unit, oy + y * unit) for x, y in pts]
d.polygon(at(quad((40, 18), (84, 46), (94, 84)) + [(40, 84)]), fill=WHITE)
d.polygon(at([(40, 18), (66, 58), (40, 84)]), fill=PALE)
wave = quad((24, 98), (36, 90), (48, 98), 400) + quad((48, 98), (60, 106), (72, 98), 400) + quad((72, 98), (84, 90), (96, 98), 400)
r = 2.5 * unit                             # a round-capped 5-unit stroke, as dots
for cx, cy in at(wave):
    d.ellipse([cx - r, cy - r, cx + r, cy + r], fill=WHITE)

d.text((72 * S, 150 * S), "Mailsail", font=ImageFont.truetype(BOLD, 88 * S), fill=WHITE)
sub = ImageFont.truetype(REG, 34 * S)
d.text((76 * S, 268 * S), "Your mail, on your own server.", font=sub, fill=MUTED)
d.text((76 * S, 316 * S), "Encrypted on your phone, offline too.", font=sub, fill=MUTED)

img.resize((W, H), Image.LANCZOS).save(OUT, optimize=True)
print(OUT)
