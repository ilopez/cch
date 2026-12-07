#!/usr/bin/env python3
"""Convert a captured terminal screen (text with 256-colour ANSI codes) to SVG.

usage: python3 docs/ansi2svg.py docs/*.ansi   ->  writes docs/<name>.svg
"""
import html
import re
import sys

CW, LH, PAD = 8.4, 18, 14  # char width, line height, padding (px)
BG, FG = "#1e1e2e", "#d0d0d0"


def xterm256(n):
    base = ["#000000", "#cd3131", "#0dbc79", "#e5e510", "#2472c8", "#bc3fbc", "#11a8cd", "#e5e5e5",
            "#666666", "#f14c4c", "#23d18b", "#f5f543", "#3b8eea", "#d670d6", "#29b8db", "#ffffff"]
    if n < 16:
        return base[n]
    if n < 232:
        n -= 16
        lv = [0, 95, 135, 175, 215, 255]
        return "#%02x%02x%02x" % (lv[n // 36], lv[(n // 6) % 6], lv[n % 6])
    g = 8 + (n - 232) * 10
    return "#%02x%02x%02x" % (g, g, g)


def parse(text):
    """Yield lines as lists of (text, fg, bg, bold) runs."""
    for line in text.split("\n"):
        runs, fg, bg, bold = [], None, None, False
        for part in re.split(r"(\x1b\[[0-9;]*m)", line):
            m = re.fullmatch(r"\x1b\[([0-9;]*)m", part)
            if not m:
                if part:
                    runs.append((part, fg, bg, bold))
                continue
            codes = [int(c) for c in m.group(1).split(";") if c] or [0]
            i = 0
            while i < len(codes):
                c = codes[i]
                if c == 0:
                    fg, bg, bold = None, None, False
                elif c == 1:
                    bold = True
                elif c == 22:
                    bold = False
                elif c in (38, 48) and i + 2 < len(codes) and codes[i + 1] == 5:
                    if c == 38:
                        fg = xterm256(codes[i + 2])
                    else:
                        bg = xterm256(codes[i + 2])
                    i += 2
                elif 30 <= c <= 37 or 90 <= c <= 97:
                    fg = xterm256(c - 30 if c < 90 else c - 82)
                elif 40 <= c <= 47 or 100 <= c <= 107:
                    bg = xterm256(c - 40 if c < 100 else c - 92)
                elif c == 39:
                    fg = None
                elif c == 49:
                    bg = None
                i += 1
        yield runs


def to_svg(text):
    lines = list(parse(text.rstrip("\n")))
    cols = max((sum(len(t) for t, *_ in runs) for runs in lines), default=80)
    w, h = cols * CW + 2 * PAD, len(lines) * LH + 2 * PAD + 22
    out = [f'<svg xmlns="http://www.w3.org/2000/svg" width="{w:.0f}" height="{h:.0f}" '
           f'font-family="ui-monospace, SFMono-Regular, Menlo, Consolas, monospace" font-size="14">',
           f'<rect width="100%" height="100%" rx="8" fill="{BG}"/>',
           # window dots
           *(f'<circle cx="{PAD + 6 + i * 18}" cy="14" r="5" fill="{c}"/>'
             for i, c in enumerate(["#ff5f57", "#febc2e", "#28c840"])),
           '<g transform="translate(0,22)">']
    for row, runs in enumerate(lines):
        x, y = PAD, PAD + row * LH
        for t, fg, bg, bold in runs:
            if bg:
                out.append(f'<rect x="{x:.1f}" y="{y}" width="{len(t) * CW:.1f}" height="{LH}" fill="{bg}"/>')
            weight = ' font-weight="bold"' if bold else ""
            out.append(f'<text x="{x:.1f}" y="{y + 13}" fill="{fg or FG}"{weight} '
                       f'xml:space="preserve" textLength="{len(t) * CW:.1f}">{html.escape(t)}</text>')
            x += len(t) * CW
    out.append("</g></svg>")
    return "\n".join(out)


for path in sys.argv[1:]:
    with open(path, encoding="utf-8") as f:
        svg = to_svg(f.read())
    dst = re.sub(r"\.ansi$", "", path) + ".svg"
    with open(dst, "w", encoding="utf-8") as f:
        f.write(svg)
    print("wrote", dst)
