#!/usr/bin/env python3
"""Draws the icon of Surfmonkey as vector paths: the SVG copies of src/assets/icon.png.

The icon is a white monkey on a rounded tile of one colour, with transparent corners. This reads the picture, finds the
colour of the tile and the radius of its corners, traces the white of the monkey with potrace into one path (the holes
in the monkey are holes in the path: fill-rule evenodd) and writes

    docs/src/assets/logo.svg     the logo of the header and the footer
    docs/public/favicon.svg      the same file, which the site serves as /favicon.svg

The SVG is 32 by 32 pixels with a viewBox of 1024 by 1024, the box of the picture, so that an <img> of it has a size
before it has loaded. The path is in relative commands with one decimal; the trace stays within a pixel of the outline of
the PNG at 1024 pixels (scripts/icons.test.mjs holds the two to each other at 256).

    pip install potracer numpy pillow
    python3 scripts/trace-icon.py
"""

from pathlib import Path

import numpy as np
import potrace
from PIL import Image

DOCS = Path(__file__).resolve().parent.parent
ICON = DOCS / "src" / "assets" / "icon.png"
OUTPUTS = [DOCS / "src" / "assets" / "logo.svg", DOCS / "public" / "favicon.svg"]

# How far potrace may move a curve from the pixels, in pixels (0.2 is its own default), and how sharp a corner has to be to
# stay a corner. A speck of this many pixels or fewer is not part of the monkey.
OPT_TOLERANCE = 0.2
ALPHA_MAX = 1.0
SPECK = 4


def tile_colour(rgba):
    """The colour of the tile: the commonest opaque colour that is not white."""
    opaque = rgba[rgba[..., 3] == 255][:, :3]
    colours, counts = np.unique(opaque, axis=0, return_counts=True)
    for index in np.argsort(-counts):
        if tuple(colours[index]) != (255, 255, 255):
            return "#%02X%02X%02X" % tuple(int(c) for c in colours[index])
    raise SystemExit("the picture has no tile")


def corner_radius(alpha):
    """The radius of the corners: what the four of them leave transparent is (4 - pi) r squared."""
    return ((1.0 - alpha / 255.0).sum() / (4 - np.pi)) ** 0.5


def tenths(value):
    return int(round(value * 10))


def number(t):
    """A number of tenths as the shortest text: 12.5, -.5, 7."""
    sign = "-" if t < 0 else ""
    whole, frac = divmod(abs(t), 10)
    if frac == 0:
        return sign + str(whole)
    return sign + (str(whole) if whole else "") + "." + str(frac)


def path_data(paths):
    """The curves of a trace as one path of relative commands."""
    parts = []
    last = None

    def emit(command, values):
        nonlocal last
        text = ""
        for i, value in enumerate(values):
            token = number(value)
            text += token if (i == 0 or token.startswith("-")) else " " + token
        # A command that repeats is written once, and a number that starts with a minus needs no space before it.
        parts.append((text if text.startswith("-") else " " + text) if command == last else command + text)
        last = command

    for curve in paths:
        start = curve.start_point
        here = (tenths(start.x), tenths(start.y))
        emit("M", here)
        last = None  # what follows an M is written with its command
        for segment in curve.segments:
            if segment.is_corner:
                a = (tenths(segment.c.x), tenths(segment.c.y))
                b = (tenths(segment.end_point.x), tenths(segment.end_point.y))
                emit("l", (a[0] - here[0], a[1] - here[1]))
                emit("l", (b[0] - a[0], b[1] - a[1]))
                here = b
            else:
                a = (tenths(segment.c1.x), tenths(segment.c1.y))
                b = (tenths(segment.c2.x), tenths(segment.c2.y))
                c = (tenths(segment.end_point.x), tenths(segment.end_point.y))
                emit("c", (a[0] - here[0], a[1] - here[1], b[0] - here[0], b[1] - here[1], c[0] - here[0], c[1] - here[1]))
                here = c
        parts.append("z")
        last = None
    return "".join(parts)


def main():
    rgba = np.array(Image.open(ICON).convert("RGBA"))
    if rgba.shape != (1024, 1024, 4):
        raise SystemExit(f"{ICON} is {rgba.shape[1]}x{rgba.shape[0]}, not 1024x1024")

    # How white a pixel is: its red (white is 255, the tile has none), and nothing where the tile is transparent.
    white = rgba[..., 0].astype(np.float32) * (rgba[..., 3].astype(np.float32) / 255.0)
    monkey = white > 127.5

    # Bitmap() inverts what it is given and traces what is dark, so it is handed what is not white.
    paths = potrace.Bitmap(~monkey).trace(
        turdsize=SPECK,
        turnpolicy=potrace.POTRACE_TURNPOLICY_MINORITY,
        alphamax=ALPHA_MAX,
        opticurve=True,
        opttolerance=OPT_TOLERANCE,
    )
    svg = (
        '<svg xmlns="http://www.w3.org/2000/svg" width="32" height="32" viewBox="0 0 1024 1024">\n'
        f'  <rect width="1024" height="1024" rx="{round(corner_radius(rgba[..., 3]))}" fill="{tile_colour(rgba)}"/>\n'
        f'  <path fill="#fff" fill-rule="evenodd" d="{path_data(paths)}"/>\n'
        "</svg>\n"
    )
    for output in OUTPUTS:
        output.write_text(svg)
        print(f"{output.relative_to(DOCS.parent)}: {len(svg)} bytes")


if __name__ == "__main__":
    main()
