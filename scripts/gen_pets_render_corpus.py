#!/usr/bin/env python3
"""Record official v0.23.6 pet rendering (agent/pet/render.py + agent/terminal_image.py, Pillow) for
synthetic spritesheets, so the Go port can be compared byte for byte. Writes the sheets to
testdata/pets/ and the expectations to testdata/golden/pets_render.json.
Usage: oracle/venv/bin/python scripts/gen_pets_render_corpus.py <src-hermes> <repo-root>"""
import hashlib, json, os, random, sys
sys.path.insert(0, sys.argv[1])
from PIL import Image, ImageDraw
from agent.pet import render as R
from agent.pet.constants import PetState, resolve_cols
from agent import terminal_image as TI

ROOT = sys.argv[2]
FIX = os.path.join(ROOT, "testdata", "pets")
os.makedirs(FIX, exist_ok=True)
rnd = random.Random(20261207)


def sheet(cols, rows, used, name):
    """cols x rows cells of 192x208; `used[r]` frames drawn per row, the rest transparent."""
    im = Image.new("RGBA", (cols * 192, rows * 208), (0, 0, 0, 0))
    d = ImageDraw.Draw(im)
    for r in range(rows):
        for c in range(min(used[r], cols)):
            x0, y0 = c * 192, r * 208
            base = (rnd.randrange(256), rnd.randrange(256), rnd.randrange(256))
            d.ellipse((x0 + 30 + c * 4, y0 + 40, x0 + 160 - c * 3, y0 + 190), fill=base + (255,))
            d.rectangle((x0 + 60, y0 + 20 + r * 3, x0 + 130, y0 + 70), fill=(base[2], base[0], base[1], 200))
            d.line((x0 + 10, y0 + 200, x0 + 182, y0 + 10 + c * 9), fill=(255, 255, 255, 128), width=5)
            for _ in range(25):  # semi-transparent speckles exercise premultiplied resampling
                px, py = x0 + rnd.randrange(192), y0 + rnd.randrange(208)
                d.rectangle((px, py, px + rnd.randrange(1, 6), py + rnd.randrange(1, 6)),
                            fill=(rnd.randrange(256), rnd.randrange(256), rnd.randrange(256), rnd.randrange(1, 256)))
    png = os.path.join(FIX, name + ".png")
    im.save(png)
    webp = os.path.join(FIX, name + ".webp")
    im.save(webp, format="WEBP", lossless=True, quality=100, method=6, exact=True)
    return png, webp


codex_png, codex_webp = sheet(4, 9, [4, 2, 2, 3, 1, 4, 2, 3, 4], "codex")
legacy_png, legacy_webp = sheet(3, 2, [3, 1], "legacy")


def h(b):
    return hashlib.sha256(b).hexdigest()


cases = []
for sheet_png, sheet_webp in ((codex_png, codex_webp), (legacy_png, legacy_webp)):
    rel_png, rel_webp = os.path.relpath(sheet_png, ROOT), os.path.relpath(sheet_webp, ROOT)
    for state in [s.value for s in PetState] + ["nonsense"]:
        for scale, ucols in ((0.33, 0), (0.5, 0), (1.0, 0), (0.33, 30), (2.0, 0)):
            cols = resolve_cols(scale, ucols)
            r = R.PetRenderer(sheet_png, mode="unicode", scale=scale, unicode_cols=cols)
            frames = r._frames(state)
            raw = R._raw_frames(str(sheet_png), state, 192, 208, 6)
            case = {"sheet": rel_png, "webp": rel_webp, "state": state, "scale": scale, "unicode_cols": ucols,
                    "cols": cols, "count": r.frame_count(state),
                    "raw_rgba": [h(f.tobytes()) for f in raw],
                    "scaled_size": [list(f.size) for f in frames],
                    "scaled_rgba": [h(f.tobytes()) for f in frames],
                    "unicode": [h(r.frame(state, i).encode()) for i in range(len(frames))]}
            if scale == 0.33 and ucols == 0 and state == "idle" and frames:
                case["unicode_text0"] = r.frame(state, 0)
            cases.append(case)

# Generic LANCZOS resize corpus (Image.resize on RGBA → premultiplied path).
resize = []
for i in range(40):
    w, hh = rnd.randint(1, 40), rnd.randint(1, 40)
    im = Image.frombytes("RGBA", (w, hh), bytes(rnd.choice([0, 255, rnd.randrange(256)]) for _ in range(w * hh * 4)))
    tw, th = rnd.randint(1, 50), rnd.randint(1, 50)
    out = im.resize((tw, th), Image.LANCZOS)
    resize.append({"w": w, "h": hh, "src": im.tobytes().hex(), "tw": tw, "th": th, "out": out.tobytes().hex()})

det = []
for env in ({}, {"TERM_PROGRAM": "vscode", "KITTY_WINDOW_ID": "1"}, {"KITTY_WINDOW_ID": "3"}, {"TERM": "xterm-kitty"},
            {"TERM": "xterm-ghostty"}, {"TERM_PROGRAM": "ghostty"}, {"TERM_PROGRAM": "WezTerm"}, {"WEZTERM_PANE": "2"},
            {"TERM_PROGRAM": "iTerm.app"}, {"ITERM_SESSION_ID": "x"}, {"TERM_PROGRAM": "mintty"}, {"TERM": "foot"},
            {"TERM": "mlterm"}, {"TERM": "xterm-sixel"}, {"TERM": "xterm-256color"}):
    saved = dict(os.environ)
    for k in ("TERM", "TERM_PROGRAM", "KITTY_WINDOW_ID", "WEZTERM_PANE", "ITERM_SESSION_ID"):
        os.environ.pop(k, None)
    os.environ.update(env)
    det.append({"env": env, "mode": TI.detect_terminal_graphics()})
    os.environ.clear()
    os.environ.update(saved)

out = {"cases": cases, "resize": resize, "detect": det}
json.dump(out, open(os.path.join(ROOT, "testdata", "golden", "pets_render.json"), "w"), ensure_ascii=False, indent=0)
print(len(cases), "render cases,", len(resize), "resize cases")
