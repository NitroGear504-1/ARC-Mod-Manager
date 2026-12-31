#!/usr/bin/env python3
"""Makes icon_windows_amd64.syso, which gives the .exe its icon and details.

Go links every .syso file next to its sources. Run it again only to change the
icon or the version. Needs Pillow."""
import io, struct, sys
from PIL import Image, ImageDraw

VERSION = (2, 7, 2, 0)


def picture(size):
    n = size * 4
    im = Image.new("RGBA", (n, n), (0, 0, 0, 0))
    d = ImageDraw.Draw(im)
    s = n / 64
    d.rounded_rectangle((0, 0, n - 1, n - 1), 12 * s, fill=(11, 15, 20, 255))
    ring = lambda r, w, a=0, b=360: d.arc(((32 - r) * s, (32 - r) * s, (32 + r) * s, (32 + r) * s), a, b, (111, 227, 255, 255), int(w * s))
    ring(23.5, 3)
    for k in range(10):
        ring(18, 5, k * 36, k * 36 + 22)
    d.ellipse((25 * s, 25 * s, 39 * s, 39 * s), fill=(233, 251, 255, 255))
    return im.resize((size, size), Image.LANCZOS)


def pad(b, n=4):
    return b + b"\0" * (-len(b) % n)


def block(key, value=b"", kids=(), text=False):
    head = key.encode("utf-16le") + b"\0\0"
    body = pad(b"\0" * 6 + head)[6:]
    data = body + value
    for k in kids:
        data = pad(b"\0" * 6 + data)[6:] + k
    return struct.pack("<HHH", 6 + len(data), len(value) // 2 if text else len(value), int(text)) + data


def version():
    a, b, c, e = VERSION
    fixed = struct.pack("<13I", 0xFEEF04BD, 0x10000, a << 16 | b, c << 16 | e, a << 16 | b, c << 16 | e, 0x3F, 0, 0x40004, 1, 0, 0, 0)
    dots = ".".join(map(str, VERSION[:3]))
    text = {"FileDescription": "Arc Mod Manager", "ProductName": "Arc Mod Manager", "FileVersion": dots, "ProductVersion": dots,
            "OriginalFilename": "ArcModManager.exe", "LegalCopyright": "GPL-3.0-only"}
    strings = [block(k, (v + "\0").encode("utf-16le"), text=True) for k, v in text.items()]
    return block("VS_VERSION_INFO", fixed, [block("StringFileInfo", kids=[block("040904B0", kids=strings, text=True)], text=True),
                                            block("VarFileInfo", kids=[block("Translation", struct.pack("<HH", 0x409, 1200))], text=True)])


MANIFEST = b"""<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
<trustInfo xmlns="urn:schemas-microsoft-com:asm.v3"><security><requestedPrivileges><requestedExecutionLevel level="asInvoker" uiAccess="false"/></requestedPrivileges></security></trustInfo>
<application xmlns="urn:schemas-microsoft-com:asm.v3"><windowsSettings><dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware><dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2</dpiAwareness><longPathAware xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">true</longPathAware><activeCodePage xmlns="http://schemas.microsoft.com/SMI/2019/WindowsSettings">UTF-8</activeCodePage></windowsSettings></application>
</assembly>
"""


def main(out):
    icons, group = {}, b""
    sizes = (16, 24, 32, 48, 64, 128, 256)
    for i, n in enumerate(sizes, 1):
        b = io.BytesIO()
        picture(n).save(b, "PNG")
        icons[i] = b.getvalue()
        group += struct.pack("<BBBBHHIH", n % 256, n % 256, 0, 0, 1, 32, len(icons[i]), i)
    group = struct.pack("<HHH", 0, 1, len(sizes)) + group
    tree = {3: icons, 14: {1: group}, 16: {1: version()}, 24: {1: MANIFEST}}

    # Folders for the kind, the number and the language, then the places of the data.
    leaves = [(t, n, d) for t in sorted(tree) for n, d in sorted(tree[t].items())]
    size = 16 + 8 * len(tree) + sum(16 + 8 * len(tree[t]) for t in tree) + 24 * len(leaves)
    entries = size
    at = pad(b"\0" * (size + 16 * len(leaves)), 8)
    place, blob = {}, b""
    for t, n, d in leaves:
        place[t, n] = len(at) + len(blob)
        blob += pad(d, 8)
    folder = lambda l: struct.pack("<IIHHHH", 0, 0, 0, 0, 0, len(l)) + b"".join(struct.pack("<II", i, p) for i, p in l)
    second = 16 + 8 * len(tree)
    third = second + sum(16 + 8 * len(tree[t]) for t in tree)
    a, b, c, e, relocs, k = [], b"", b"", b"", [], 0
    for t in sorted(tree):
        a.append((t, 0x80000000 | (second + len(b))))
        l = []
        for n in sorted(tree[t]):
            l.append((n, 0x80000000 | (third + 24 * k)))
            c += folder([(0x409, entries + 16 * k)])
            relocs.append(entries + 16 * k)
            e += struct.pack("<IIII", place[t, n], len(tree[t][n]), 0, 0)
            k += 1
        b += folder(l)
    data = pad(folder(a) + b + c + e, 8) + blob
    head = 20 + 40
    reloc = b"".join(struct.pack("<IIH", r, 0, 3) for r in relocs)  # IMAGE_REL_AMD64_ADDR32NB
    coff = struct.pack("<HHIIIHH", 0x8664, 1, 0, head + len(data) + len(reloc), 1, 0, 0)
    section = struct.pack("<8sIIIIIIHHI", b".rsrc", 0, 0, len(data), head, head + len(data), 0, len(relocs), 0, 0x40000040)
    symbol = struct.pack("<8sIhHBB", b".rsrc", 0, 1, 0, 3, 0)
    open(out, "wb").write(coff + section + data + reloc + symbol + struct.pack("<I", 4))


main(sys.argv[1] if len(sys.argv) > 1 else "icon_windows_amd64.syso")
