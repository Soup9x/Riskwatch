# Draws the Apple TV app icon layers and top shelf images into an asset catalog:
#   python3 tools/icons.py Riskwatch/Assets.xcassets
# (needs Pillow and the Inter font). The logo is the sidebar's eye (web/public/favicon.svg).
import json, os, sys
from PIL import Image, ImageDraw, ImageFont
root = sys.argv[1]
brand = os.path.join(root, "App Icon & Top Shelf Image.brandassets")
INFO = {"author": "xcode", "version": 1}
RED_TOP, RED_BOT = (0x9b, 0x1c, 0x1c), (0x4c, 0x0f, 0x0f)
PINK = (0xfe, 0xca, 0xca, 255)
FONT = "/usr/share/fonts/opentype/inter/Inter-Bold.otf"

def write(path, obj):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w") as f:
        json.dump(obj, f, indent=2); f.write("\n")

def gradient(w, h, top, bot):
    im = Image.new("RGBA", (w, h))
    d = ImageDraw.Draw(im)
    for y in range(h):
        t = y / max(1, h - 1)
        d.line([(0, y), (w, y)], fill=tuple(int(a + (b - a) * t) for a, b in zip(top, bot)) + (255,))
    return im

def eye(d, cx, cy, r):
    # The sidebar's logo: a ring and a dot (favicon.svg: r 8.5, stroke 2.6, dot 3.2 in 32).
    ring = r * 8.5 / 8.5
    sw = r * 2.6 / 8.5
    d.ellipse([cx - ring - sw / 2, cy - ring - sw / 2, cx + ring + sw / 2, cy + ring + sw / 2], fill=PINK)
    inner = ring - sw / 2
    d.ellipse([cx - inner, cy - inner, cx + inner, cy + inner], fill=(0, 0, 0, 0))
    dot = r * 3.2 / 8.5
    d.ellipse([cx - dot, cy - dot, cx + dot, cy + dot], fill=PINK)

def stack(name, w, h, scales):
    base = os.path.join(brand, name + ".imagestack")
    write(os.path.join(base, "Contents.json"), {"info": INFO, "layers": [{"filename": "Front.imagestacklayer"}, {"filename": "Back.imagestacklayer"}]})
    for layer in ["Front", "Back"]:
        ldir = os.path.join(base, layer + ".imagestacklayer")
        write(os.path.join(ldir, "Contents.json"), {"info": INFO})
        images = []
        for s in scales:
            W, H = w * s, h * s
            fn = f"{layer.lower()}@{s}x.png" if s > 1 else f"{layer.lower()}.png"
            if layer == "Back":
                im = gradient(W, H, RED_TOP, RED_BOT)
            else:
                im = Image.new("RGBA", (W, H), (0, 0, 0, 0))
                eye(ImageDraw.Draw(im), W / 2, H / 2, H * 0.27)
            if layer == "Back":
                im = im.convert("RGB")
            im.save(os.path.join(ldir, "Content.imageset", fn))
            images.append({"idiom": "tv", "scale": f"{s}x", "filename": fn})
        write(os.path.join(ldir, "Content.imageset", "Contents.json"), {"images": images, "info": INFO})

def shelf(name, w, h):
    d = os.path.join(brand, name + ".imageset")
    os.makedirs(d, exist_ok=True)
    images = []
    for s in [1, 2]:
        W, H = w * s, h * s
        im = Image.new("RGB", (W, H), (0x0b, 0x0b, 0x0c))
        dr = ImageDraw.Draw(im)
        font = ImageFont.truetype(FONT, int(H * 0.2))
        text = "Riskwatch"
        tw = dr.textlength(text, font=font)
        r = H * 0.13
        gap = H * 0.08
        total = 2 * r * 1.15 + gap + tw
        x0 = (W - total) / 2
        dr.rounded_rectangle([x0, H / 2 - r * 1.15, x0 + 2 * r * 1.15, H / 2 + r * 1.15], radius=r * 0.5, fill=(0x7f, 0x1d, 0x1d))
        layer = Image.new("RGBA", (W, H), (0, 0, 0, 0))
        eye(ImageDraw.Draw(layer), x0 + r * 1.15, H / 2, r * 0.62)
        im.paste(layer, (0, 0), layer)
        dr.text((x0 + 2 * r * 1.15 + gap, H / 2), text, font=font, fill=(0xf4, 0xf4, 0xf5), anchor="lm")
        fn = f"shelf@{s}x.png" if s > 1 else "shelf.png"
        im.save(os.path.join(d, fn))
        images.append({"idiom": "tv", "scale": f"{s}x", "filename": fn})
    write(os.path.join(d, "Contents.json"), {"images": images, "info": INFO})

os.makedirs(os.path.join(brand), exist_ok=True)
for name in ["App Icon", "App Icon - App Store"]:
    for layer in ["Front", "Back"]:
        os.makedirs(os.path.join(brand, name + ".imagestack", layer + ".imagestacklayer", "Content.imageset"), exist_ok=True)
stack("App Icon", 400, 240, [1, 2])
stack("App Icon - App Store", 1280, 768, [1])
shelf("Top Shelf Image", 1920, 720)
shelf("Top Shelf Image Wide", 2320, 720)
write(os.path.join(brand, "Contents.json"), {"assets": [
    {"filename": "App Icon - App Store.imagestack", "idiom": "tv", "role": "primary-app-icon", "size": "1280x768"},
    {"filename": "App Icon.imagestack", "idiom": "tv", "role": "primary-app-icon", "size": "400x240"},
    {"filename": "Top Shelf Image Wide.imageset", "idiom": "tv", "role": "top-shelf-image-wide", "size": "2320x720"},
    {"filename": "Top Shelf Image.imageset", "idiom": "tv", "role": "top-shelf-image", "size": "1920x720"},
], "info": INFO})
write(os.path.join(root, "Contents.json"), {"info": INFO})
write(os.path.join(root, "AccentColor.colorset", "Contents.json"), {"colors": [{"idiom": "universal", "color": {"color-space": "srgb", "components": {"red": "0.702", "green": "0.125", "blue": "0.165", "alpha": "1.000"}}}], "info": INFO})
