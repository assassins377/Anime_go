#!/usr/bin/env python3
"""Иконки PWA из логотипа favicon (H+ на #c2185b). Выход: web/static/icons/."""
from pathlib import Path
from PIL import Image, ImageDraw, ImageFont

ROOT = Path(__file__).resolve().parents[1]
OUT = ROOT / "web/static/icons"
BG = (0xC2, 0x18, 0x5B, 255)
WHITE = (255, 255, 255, 255)
FONT_PATH = "/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf"

def draw_logo(size, *, maskable=False, square=False):
    img = Image.new("RGBA", (size, size), BG if (maskable or square) else (0, 0, 0, 0))
    draw = ImageDraw.Draw(img)
    if maskable:
        content = int(size * 0.72)
        offset = (size - content) // 2
    else:
        content, offset = size, 0
    radius = max(1, int(content * 7 / 32))
    box = (offset, offset, offset + content - 1, offset + content - 1)
    if not (maskable or square):
        draw.rounded_rectangle(box, radius=radius, fill=BG)
    fs = int(content * 15 / 32)
    font = ImageFont.truetype(FONT_PATH, fs)
    cx = offset + content / 2
    cy = offset + content / 2 + content * 0.04
    draw.text((cx, cy), "H+", font=font, fill=WHITE, anchor="mm")
    if not (maskable or square):
        mask = Image.new("L", (size, size), 0)
        ImageDraw.Draw(mask).rounded_rectangle((0, 0, size - 1, size - 1), radius=radius, fill=255)
        img.putalpha(mask)
    else:
        img = img.convert("RGB")
    return img

def main():
    OUT.mkdir(parents=True, exist_ok=True)
    draw_logo(192).save(OUT / "icon-192.png", optimize=True)
    draw_logo(512).save(OUT / "icon-512.png", optimize=True)
    draw_logo(192, maskable=True).save(OUT / "icon-192-maskable.png", optimize=True)
    draw_logo(512, maskable=True).save(OUT / "icon-512-maskable.png", optimize=True)
    draw_logo(180, square=True).save(OUT / "apple-touch-icon.png", optimize=True)

if __name__ == "__main__":
    main()
