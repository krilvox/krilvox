#!/usr/bin/env python3
"""Рисует иконку приложения и сохраняет PNG/ICO в assets/."""

from pathlib import Path

from PIL import Image, ImageDraw

SIZE = 512
BG_TOP = (37, 99, 235)
BG_BOTTOM = (14, 165, 233)
WHITE = (255, 255, 255, 255)


def rounded_mask(size: int, radius: int) -> Image.Image:
    mask = Image.new("L", (size, size), 0)
    ImageDraw.Draw(mask).rounded_rectangle(
        (0, 0, size - 1, size - 1), radius=radius, fill=255
    )
    return mask


def main() -> None:
    img = Image.new("RGBA", (SIZE, SIZE), (0, 0, 0, 0))
    px = img.load()
    for y in range(SIZE):
        t = y / (SIZE - 1)
        color = tuple(int(BG_TOP[i] * (1 - t) + BG_BOTTOM[i] * t) for i in range(3)) + (
            255,
        )
        for x in range(SIZE):
            px[x, y] = color
    img.putalpha(rounded_mask(SIZE, 112))

    draw = ImageDraw.Draw(img)
    # Щит
    shield = [
        (256, 92),
        (386, 136),
        (386, 250),
        (369, 318),
        (330, 372),
        (256, 420),
        (182, 372),
        (143, 318),
        (126, 250),
        (126, 136),
    ]
    draw.polygon(shield, fill=WHITE)
    inner = [
        (256, 128),
        (356, 160),
        (356, 248),
        (343, 302),
        (313, 344),
        (256, 382),
        (199, 344),
        (169, 302),
        (156, 248),
        (156, 160),
    ]
    draw.polygon(inner, fill=(23, 37, 84, 255))

    # Три маршрута, сходящиеся в одну точку
    c = (256, 262)
    nodes = [(204, 200), (308, 200), (256, 328)]
    for x, y in nodes:
        draw.line((x, y, c[0], c[1]), fill=WHITE, width=14)
    for x, y in nodes:
        draw.ellipse(
            (x - 16, y - 16, x + 16, y + 16),
            fill=(56, 189, 248, 255),
            outline=WHITE,
            width=6,
        )
    draw.ellipse((c[0] - 24, c[1] - 24, c[0] + 24, c[1] + 24), fill=WHITE)
    draw.ellipse((c[0] - 10, c[1] - 10, c[0] + 10, c[1] + 10), fill=(37, 99, 235, 255))

    out = Path(__file__).resolve().parent.parent / "assets"
    out.mkdir(parents=True, exist_ok=True)
    img.resize((256, 256), Image.LANCZOS).save(out / "krilvox.png")
    img.resize((64, 64), Image.LANCZOS).save(out / "icon_64.png")
    (out / "icon_64.rgba").write_bytes(img.resize((64, 64), Image.LANCZOS).tobytes())
    img.save(
        out / "krilvox.ico",
        sizes=[
            (16, 16),
            (24, 24),
            (32, 32),
            (48, 48),
            (64, 64),
            (128, 128),
            (256, 256),
        ],
    )


if __name__ == "__main__":
    main()
