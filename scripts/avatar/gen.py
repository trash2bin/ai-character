"""Генерация аватара через Polza Media API: базовый кадр и правки выражения по референсу.

Способ фиксирован ниже в STYLE и PARAMS, персонаж — в CHARACTER: меняется он, способ нет.
"""

from __future__ import annotations

import argparse
import base64
import json
import os
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

from PIL import Image

API = os.environ.get("AVATAR_API", "https://polza.ai/api/v1")
ROOT = Path(__file__).resolve().parents[2]
MASTERS = ROOT / ".cache" / "avatar"
ASSETS = ROOT / "web" / "public" / "avatar"

# Проверено на qwen/image-2.1: альфа настоящая, каймы на тёмном фоне нет, правка держит лицо.
# google/gemini-nano-banana-3 недоступна (нет ключа провайдера), bytedance/seedream-5-5
# рисует цифровую живопись и резервирует под запрос 16,36 ₽.
PARAMS = {"model": "qwen/image-2.1", "aspect_ratio": "1:1", "image_resolution": "1K", "background": "transparent"}

STATES = ("neutral", "bright", "calm", "low", "tired", "tense", "closed")
SIZES = ((1024, ""), (256, "-256"), (64, "-64"))
BACKGROUND = (38, 45, 63, 255)
MAX_BYTES = 250_000
POLL_INTERVAL = 5
POLL_LIMIT = 60

CHARACTER = """The person: a Russian woman of 33, assistant to the projectionist at an old
cinema in Saint Petersburg. Adult proportions: a wide jaw, a firm square-ish chin,
small eyes with narrow eyelids, a straight nose. Not a teenager, no doll
proportions, no anime proportions. Dark ash-brown hair gathered carelessly and
tied up in a loose bun, one thick strand fallen across the temple. No makeup.
Tired eyes, heavy eyelids, one flat hard-edged shadow shape under each eye. A
lived-in face: the jaw slightly uneven, the nose slightly off-centre, one eyebrow
a little higher than the other — asymmetry comes from shape, not from texture.
Plain dark charcoal sweater, one muted plum accent at the collar."""

STYLE = """Style: cartoon illustration, cel-shaded. Every surface is painted in exactly two
flat tones: a base colour and one darker shadow shape with hard edges. No
gradients, no soft shadows, no specular highlights, no texture, no noise, no
freckles, no blush, no pores. Hair is drawn as three to five large solid masses,
not strands. Clothing is one flat colour plus one shadow, no knit texture, no
seams, no small folds. A thick clean outline of constant width around the
silhouette and around the major shapes. Light from the upper left is expressed by
shadow shapes alone. Limited palette: dark blue-grey #303a52, plum #9e579d and
dusty pink #fc85ae on clothing only, never on skin and never in the background."""

FRAMING = """Framing: head and shoulders, facing the camera, eyes into the lens, face centred,
the head fills about 60% of the frame height, the whole silhouette fits inside the
frame with at least 8% empty space on all four sides, shoulders not cropped by the
frame edges, room above the hair for a round crop."""

BACKGROUND_BLOCK = """Background: fully transparent, cut out cleanly, no light fringe or halo around
the hair, no shadow cast on the background."""

AVOID = """Avoid: photorealism, 3D render, anime, cyberpunk, glossy AI-beauty, airbrushed
skin, rendered lighting, detailed fabric, jewellery, props, hands, text, letters,
frames, watermark, signature, vignette."""

KEEP = """Keep everything else identical: the same person and the same face, the same hair
and the same loose strand, the same sweater and collar accent, the same head and
shoulders framing and the same position in the frame, the same light from the
upper left, the same limited palette, the same cel-shaded style with two tones per
surface and the same outline, the same clean cut-out on a fully transparent
background with no halo.

No text, no props, no jewellery, no change of background, no extra crop."""

EDITS = {
    "bright": "the corners of the mouth lift into a barely noticeable smile, the eyes open "
    "slightly wider, the eyebrows lift a little, more energy in the look",
    "calm": "soft relaxed gaze straight into the lens, eyebrows relaxed and level, lips closed "
    "and neutral, the face a little softer than before",
    "low": "the gaze lowered slightly, the eyelids heavier, the corners of the mouth slightly "
    "down, less energy in the face",
    "tired": "the eyes half closed with drooping eyelids, the corners of the mouth down, the "
    "whole face showing the end of a long shift",
    "tense": "the eyebrows drawn together, the lips pressed into a thin line, the jaw slightly "
    "tight, the look sharp and guarded",
    "closed": "both eyes fully closed, the eyelids shut, lashes touching, the rest of the face "
    "keeps its calm attentive expression and no smile",
}


class PolzaError(RuntimeError):
    pass


def prompt(state: str) -> str:
    if state == "neutral":
        return "\n\n".join((CHARACTER, FRAMING, STYLE, BACKGROUND_BLOCK, AVOID))
    return f"Edit the attached portrait. Change only the expression: {EDITS[state]}.\n\n{KEEP}"


def payload(state: str, reference: Path | None, params: dict) -> dict:
    body = {"prompt": prompt(state), **params}
    if reference is not None:
        body["images"] = [{"type": "base64", "data": base64.b64encode(reference.read_bytes()).decode()}]
    return {"model": params["model"], "async": True, "input": body}


def call(url: str, key: str, body: dict | None = None) -> dict:
    data = json.dumps(body).encode() if body is not None else None
    request = urllib.request.Request(url, data=data, method="POST" if data else "GET")
    request.add_header("Authorization", f"Bearer {key}")
    request.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(request, timeout=300) as response:
            return json.loads(response.read())
    except urllib.error.HTTPError as error:
        raise PolzaError(f"{error.code}: {error.read()[:400].decode(errors='replace')}") from error


def wait(key: str, created: dict) -> dict:
    if created.get("status") == "completed":
        return created
    task_id = created.get("id") or created.get("taskId")
    if not task_id:
        raise PolzaError(f"в ответе нет id: {created}")
    for _ in range(POLL_LIMIT):
        time.sleep(POLL_INTERVAL)
        state = call(f"{API}/media/{task_id}", key)
        if state.get("status") == "completed":
            return state
        if state.get("status") in ("failed", "cancelled"):
            error = state.get("error") or {}
            raise PolzaError(f"{task_id}: {error.get('code')} {error.get('message')}")
    raise PolzaError(f"{task_id}: не дождались за {POLL_INTERVAL * POLL_LIMIT} с")


def image_url(result: dict) -> str:
    data = result.get("data")
    if isinstance(data, list):
        data = data[0] if data else None
    url = (data or {}).get("url")
    if not url:
        raise PolzaError(f"в ответе нет url: {result}")
    return url


def generate(key: str, state: str, reference: Path | None, params: dict) -> None:
    result = wait(key, call(f"{API}/media", key, payload(state, reference, params)))
    target = MASTERS / f"{state}.png"
    with urllib.request.urlopen(image_url(result), timeout=180) as response:
        target.write_bytes(response.read())
    cost = (result.get("usage") or {}).get("cost_rub")
    print(f"  {state:<8} {target.stat().st_size // 1024:>5} КБ мастер" + (f", {cost} ₽" if cost else ""))
    for warning in result.get("warnings") or []:
        print(f"  предупреждение: {warning}")


def deliver(master: Path, state: str, sizes=SIZES) -> None:
    image = Image.open(master).convert("RGBA")
    if image.getchannel("A").getextrema() == (255, 255):
        print(f"  {state:<8} БЕЗ АЛЬФЫ: фон не прозрачный, нужен маттинг")
    for width, suffix in sizes:
        frame = image if width == image.width else image.resize((width, width), Image.LANCZOS)
        target = ASSETS / f"{state}{suffix}.webp"
        frame.save(target, "WEBP", quality=88, alpha_quality=100, method=6)
        print(f"  {target.name:<18} {width}x{width} {target.stat().st_size // 1024:>4} КБ")
    if not any(width == image.width for width, _ in sizes):
        return
    lossless = ASSETS / f"{state}.png"
    image.save(lossless, "PNG", optimize=True, compress_level=9)
    size = lossless.stat().st_size
    if size > MAX_BYTES:
        lossless.unlink()
        print(f"  {state}.png {size // 1024} КБ — больше 250 КБ, оставил только webp")
    else:
        print(f"  {lossless.name:<18} {image.width}x{image.height} {size // 1024:>4} КБ")


def review() -> None:
    frames = [(state, Image.open(ASSETS / f"{state}.webp").convert("RGBA")) for state in STATES]
    cell, gap = 240, 14
    sheet = Image.new("RGBA", (cell * 4 + gap * 5, cell * 2 + gap * 3), BACKGROUND)
    for index, (_, frame) in enumerate(frames):
        column, row = index % 4, index // 4
        sheet.alpha_composite(frame.resize((cell, cell), Image.LANCZOS),
                              (gap + column * (cell + gap), gap + row * (cell + gap)))
    sheet.save(MASTERS / "review.png")
    strip = Image.new("RGBA", (46 * len(frames) + 10, 56), BACKGROUND)
    for index, (_, frame) in enumerate(frames):
        strip.alpha_composite(frame.resize((36, 36), Image.LANCZOS), (10 + index * 46, 10))
    strip.save(MASTERS / "review-36.png")
    print(f"лист приёмки: {MASTERS / 'review.png'} и {MASTERS / 'review-36.png'}")


def main() -> int:
    parser = argparse.ArgumentParser(
        description="сгенерировать ассеты аватара",
        epilog="Способ: правка по референсу от neutral, а не цепочкой. Кадр ≈3 ₽ на qwen/image-2.1.",
    )
    parser.add_argument("--model", default=PARAMS["model"])
    parser.add_argument("--resolution", default=PARAMS["image_resolution"])
    parser.add_argument("--reuse", action="store_true", help="не звать API, взять мастера из .cache/avatar")
    parser.add_argument("--only", default="", help="через запятую: neutral,bright,…")
    parser.add_argument("--sizes", default="1024,256,64", help="размеры через запятую: 1024,256,64")
    parser.add_argument("--dry-run", action="store_true", help="напечатать промпты и выйти")
    args = parser.parse_args()

    params = {**PARAMS, "model": args.model, "image_resolution": args.resolution}
    suffixes = {"1024": "", "256": "-256", "64": "-64"}
    try:
        sizes = tuple((int(size), suffixes[size]) for size in args.sizes.split(",") if size)
    except KeyError:
        parser.error(f"размеры только из {', '.join(suffixes)}")
    states = [state.strip() for state in args.only.split(",") if state.strip()] or list(STATES)
    unknown = [state for state in states if state not in STATES]
    if unknown:
        parser.error(f"неизвестные состояния: {', '.join(unknown)}")

    MASTERS.mkdir(parents=True, exist_ok=True)
    ASSETS.mkdir(parents=True, exist_ok=True)

    if args.dry_run:
        for state in states:
            reference = None if state == "neutral" else MASTERS / "neutral.png"
            body = payload(state, reference if reference and reference.exists() else None, params)
            if "images" in body["input"]:
                body["input"]["images"] = [{"type": "base64", "data": "<base64>"}]
            print(f"--- {state}\n{body['input']['prompt']}\n")
        return 0

    if not args.reuse:
        key = os.environ.get("POLZA_API_KEY")
        if not key:
            print("нужен POLZA_API_KEY из консоли polza.ai", file=sys.stderr)
            return 1
        print(f"модель {params['model']}, {params['image_resolution']}")
        if "neutral" in states:
            generate(key, "neutral", None, params)
        base = MASTERS / "neutral.png"
        for state in states:
            if state == "neutral":
                continue
            if not base.exists():
                print(f"нет базового кадра {base}", file=sys.stderr)
                return 1
            generate(key, state, base, params)

    missing = [state for state in states if not (MASTERS / f"{state}.png").exists()]
    if missing:
        print(f"нет мастеров: {', '.join(missing)}", file=sys.stderr)
        return 1

    print("сборка ассетов в web/public/avatar")
    for state in states:
        deliver(MASTERS / f"{state}.png", state, sizes)
    if all((ASSETS / f"{state}.webp").exists() for state in STATES):
        review()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
