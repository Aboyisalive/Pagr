#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""Regenerate PaGR PWA icons and favicons from assets/icon.png.

Home-screen (PWA / apple-touch) icons keep the dark brand background --
launchers mask them into circles, squircles and rounded squares, so the
background must bleed to every edge -- but the notebook logo itself is
scaled up to fill the safe zone: 80% of the canvas height for the
"any" and apple-touch icons, 78% for the maskable icon so no logo pixel
reaches the circular mask edge (the source logo's farthest pixel sits
at ~62.5% of its height from its centre, so 78% keeps it inside a
49%-of-canvas radius). Previously the logo occupied only ~64% of the
height and looked lost on the home screen.

Browser-tab favicons are the opposite: the icon only, on a fully
transparent background, at 94% of the canvas height for legibility at
16-32px. The alpha silhouette is derived from the source by closing
the narrow channels between the spiral rings and filling interior
holes, so the dark spiral arcs and the dog-ear outline -- details that
are nearly the background colour -- stay opaque and the white spirals
remain readable on light browser chrome.

Requires Pillow. Run from anywhere:  python3 scripts/generate-icons.py
"""

from collections import deque
from pathlib import Path

from PIL import Image, ImageChops, ImageFilter

ROOT = Path(__file__).resolve().parent.parent
SOURCE = ROOT / "assets" / "icon.png"

# Logo height as a fraction of the square canvas, per icon family.
PWA_LOGO_HEIGHT = 0.80
MASKABLE_LOGO_HEIGHT = 0.78
FAVICON_LOGO_HEIGHT = 0.94


def load_source() -> tuple[Image.Image, tuple[int, int, int], tuple[int, int, int, int]]:
    src = Image.open(SOURCE).convert("RGB")
    background = src.getpixel((0, 0))
    diff = ImageChops.difference(src, Image.new("RGB", src.size, background))
    mask = diff.convert("L").point(lambda v: 255 if v > 30 else 0)
    bbox = mask.getbbox()
    if bbox is None:
        raise SystemExit(f"no logo found in {SOURCE}")
    return src, background, bbox


def resize_rgba(image: Image.Image, size: tuple[int, int]) -> Image.Image:
    """Resize RGBA via premultiplied alpha so transparent pixels (whose
    RGB is the dark source background) do not halo the edges."""
    premultiplied = Image.new("RGBA", image.size)
    src_px = image.load()
    dst_px = premultiplied.load()
    for y in range(image.height):
        for x in range(image.width):
            r, g, b, a = src_px[x, y]
            dst_px[x, y] = (r * a // 255, g * a // 255, b * a // 255, a)
    resized = premultiplied.resize(size, Image.LANCZOS)
    out = Image.new("RGBA", size)
    src_px = resized.load()
    dst_px = out.load()
    for y in range(size[1]):
        for x in range(size[0]):
            r, g, b, a = src_px[x, y]
            if a:
                dst_px[x, y] = (
                    min(255, r * 255 // a),
                    min(255, g * 255 // a),
                    min(255, b * 255 // a),
                    a,
                )
    return out


def place(logo: Image.Image, canvas_size: int, height_fraction: float,
          background: tuple[int, int, int] | None) -> Image.Image:
    target_h = round(canvas_size * height_fraction)
    target_w = round(target_h * logo.width / logo.height)
    if logo.mode == "RGBA":
        resized = resize_rgba(logo, (target_w, target_h))
    else:
        resized = logo.resize((target_w, target_h), Image.LANCZOS)
    offset = ((canvas_size - target_w) // 2, (canvas_size - target_h) // 2)
    if background is None:
        canvas = Image.new("RGBA", (canvas_size, canvas_size), (0, 0, 0, 0))
        canvas.paste(resized, offset, resized)
    else:
        canvas = Image.new("RGB", (canvas_size, canvas_size), background)
        canvas.paste(resized, offset)
    return canvas


def transparent_logo(src: Image.Image, background: tuple[int, int, int]) -> Image.Image:
    """Source logo as RGBA: silhouette alpha, interior details opaque."""
    diff = ImageChops.difference(src, Image.new("RGB", src.size, background))
    mask = diff.convert("L").point(lambda v: 255 if v > 18 else 0)
    # Closing bridges the channels between spiral rings so the dark
    # arcs beneath them become interior, then fill every interior hole.
    closed = mask.filter(ImageFilter.MaxFilter(25)).filter(ImageFilter.MinFilter(25))
    width, height = closed.size
    pixels = closed.load()
    exterior = bytearray(width * height)
    queue: deque[tuple[int, int]] = deque([(0, 0)])
    exterior[0] = 1
    while queue:
        x, y = queue.popleft()
        for dx, dy in ((1, 0), (-1, 0), (0, 1), (0, -1)):
            nx, ny = x + dx, y + dy
            if 0 <= nx < width and 0 <= ny < height:
                idx = ny * width + nx
                if not exterior[idx] and pixels[nx, ny] == 0:
                    exterior[idx] = 1
                    queue.append((nx, ny))
    alpha = Image.new("L", (width, height), 0)
    alpha_px = alpha.load()
    for y in range(height):
        row = y * width
        for x in range(width):
            if not exterior[row + x]:
                alpha_px[x, y] = 255
    alpha = alpha.filter(ImageFilter.GaussianBlur(1.2))
    rgba = src.convert("RGBA")
    rgba.putalpha(alpha)
    bbox = alpha.point(lambda v: 255 if v > 10 else 0).getbbox()
    return rgba.crop(bbox)


def main() -> None:
    src, background, bbox = load_source()
    opaque_logo = src.crop(bbox)
    clear_logo = transparent_logo(src, background)
    print(f"source {SOURCE.relative_to(ROOT)} {src.size} "
          f"background={background} logo bbox={bbox} "
          f"({bbox[2] - bbox[0]}x{bbox[3] - bbox[1]})")

    outputs: list[tuple[Path, Image.Image]] = []
    for size, fraction, names in (
        (192, PWA_LOGO_HEIGHT, ("web/public/pwa-192x192.png", "assets/pwa-192.png")),
        (512, PWA_LOGO_HEIGHT, ("web/public/pwa-512x512.png", "assets/pwa-512.png")),
        (512, MASKABLE_LOGO_HEIGHT,
         ("web/public/maskable-512x512.png", "assets/maskable-512.png")),
        (180, PWA_LOGO_HEIGHT,
         ("web/public/apple-touch-icon.png", "assets/apple-touch-icon.png")),
    ):
        icon = place(opaque_logo, size, fraction, background)
        outputs.extend((ROOT / name, icon) for name in names)

    favicons: dict[int, Image.Image] = {}
    for size in (64, 48, 32, 16):
        favicons[size] = place(clear_logo, size, FAVICON_LOGO_HEIGHT, None)
    for size in (64, 32, 16):
        for name in (f"web/public/favicon-{size}.png", f"assets/favicon-{size}.png"):
            outputs.append((ROOT / name, favicons[size]))

    for path, image in outputs:
        image.save(path, optimize=True)
        print(f"wrote {path.relative_to(ROOT)} {image.size} {image.mode}")

    for name in ("web/public/favicon.ico", "assets/favicon.ico"):
        path = ROOT / name
        favicons[48].save(
            path,
            format="ICO",
            sizes=[(16, 16), (32, 32), (48, 48)],
            append_images=[favicons[32], favicons[16]],
        )
        print(f"wrote {path.relative_to(ROOT)} ICO 16/32/48 RGBA")


if __name__ == "__main__":
    main()
