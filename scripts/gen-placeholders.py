#!/usr/bin/env python3
"""Генерирует собственные SVG-заглушки обложек и кадров (детерминированно, без сторонних изображений).

python3 scripts/gen-placeholders.py  ->  web/static/placeholders/cover-01..20.svg, frame-01..08.svg
"""
import colorsys, os, random

ROOT = os.path.join(os.path.dirname(__file__), "..")
# Сайт (web/static) и макет (preview/placeholders — относительные пути работают и через file://, и с веб-сервером в корне preview/).
OUTS = [os.path.join(ROOT, "web", "static", "placeholders"), os.path.join(ROOT, "preview", "placeholders")]

def hexc(h, s, l):
    r, g, b = colorsys.hls_to_rgb(h % 1, l, s)
    return "#%02x%02x%02x" % (int(r * 255), int(g * 255), int(b * 255))

def svg(w, h, seed, label):
    rnd = random.Random(seed)
    hue = rnd.random()
    c1, c2, c3 = hexc(hue, .55, .32), hexc(hue + .12, .6, .18), hexc(hue + .5, .7, .62)
    shapes = []
    for _ in range(6):
        x, y, r = rnd.randint(0, w), rnd.randint(0, h), rnd.randint(w // 10, w // 3)
        shapes.append(f'<circle cx="{x}" cy="{y}" r="{r}" fill="{c3}" opacity="{rnd.uniform(.06, .22):.2f}"/>')
    for _ in range(3):
        y = rnd.randint(0, h)
        shapes.append(f'<rect x="-10" y="{y}" width="{w + 20}" height="{rnd.randint(4, 18)}" fill="#fff" opacity=".07" transform="rotate({rnd.randint(-25, 25)} {w // 2} {y})"/>')
    fs = w // 14
    return f'''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w} {h}" width="{w}" height="{h}" role="img" aria-label="Заглушка {label}">
<defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="{c1}"/><stop offset="1" stop-color="{c2}"/></linearGradient></defs>
<rect width="{w}" height="{h}" fill="url(#g)"/>
{chr(10).join(shapes)}
<text x="{w // 2}" y="{h - fs * 1.4:.0f}" text-anchor="middle" font-family="system-ui,sans-serif" font-size="{fs}" fill="#fff" opacity=".55">{label}</text>
</svg>
'''

for OUT in OUTS:
    os.makedirs(OUT, exist_ok=True)
    for i in range(1, 21):
        open(os.path.join(OUT, f"cover-{i:02d}.svg"), "w").write(svg(400, 600, f"cover{i}", f"обложка {i:02d}"))
    for i in range(1, 9):
        open(os.path.join(OUT, f"frame-{i:02d}.svg"), "w").write(svg(640, 360, f"frame{i}", f"кадр {i:02d}"))
