#!/usr/bin/env python3
"""Generate cmd/intercut/rsrc_windows_amd64.syso from resources/icon.ico and mygo.json.

Produces a COFF .rsrc object matching MyGo's official winres.go layout:
  - RT_ICON (3) + RT_GROUP_ICON (14, ID=1): preserves every frame of resources/icon.ico
    (including optically compensated <=32px frames)
  - RT_VERSION (16, ID=1): VS_VERSIONINFO with ProductName / MyGoIdentifier
  - RT_MANIFEST (24, ID=1): PerMonitorV2 DPI + Common Controls 6 + UTF-8
"""

import json
import os
import struct
import sys

RT_ICON = 3
RT_GROUP_ICON = 14
RT_VERSION = 16
RT_MANIFEST = 24
LANG_EN_US = 0x0409


def parse_ico(ico_bytes: bytes):
    reserved, itype, count = struct.unpack_from("<HHH", ico_bytes, 0)
    if reserved != 0 or itype != 1 or count == 0:
        raise ValueError(f"Invalid ICO header: {(reserved, itype, count)}")
    entries = []
    for i in range(count):
        w, h, color_count, resv, planes, bpp, size, offset = struct.unpack_from(
            "<BBBBHHII", ico_bytes, 6 + 16 * i
        )
        img = ico_bytes[offset : offset + size]
        entries.append((w, h, color_count, resv, planes or 1, bpp or 32, img))
    return entries


def build_manifest(identifier: str, version=(0, 1, 0, 0)) -> bytes:
    safe_id = "".join(c for c in identifier if c.isalnum() or c in ".-") or "com.azurenigmas.intercut"
    v = ".".join(str(x) for x in version)
    xml = f"""<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity type="win32" name="{safe_id}" version="{v}" processorArchitecture="*"/>
  <dependency>
    <dependentAssembly>
      <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
    </dependentAssembly>
  </dependency>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application>
      <supportedOS Id="{{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}}"/>
    </application>
  </compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3">
    <windowsSettings>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2</dpiAwareness>
      <activeCodePage xmlns="http://schemas.microsoft.com/SMI/2019/WindowsSettings">UTF-8</activeCodePage>
    </windowsSettings>
  </application>
</assembly>
"""
    return xml.encode("utf-8")


def encode_ver_node(key: str, text: bool, value: bytes, value_len: int, children=None) -> bytes:
    children = children or []
    buf = bytearray(6)
    buf.extend((key + "\x00").encode("utf-16le"))
    while len(buf) % 4 != 0:
        buf.append(0)
    buf.extend(value)
    for child in children:
        while len(buf) % 4 != 0:
            buf.append(0)
        buf.extend(child)
    struct.pack_into("<HHH", buf, 0, len(buf), value_len, 1 if text else 0)
    return bytes(buf)


def build_version_info(name: str, identifier: str, version_str="0.1.0") -> bytes:
    parts = [int(x) for x in version_str.split("-")[0].split(".") if x.isdigit()]
    while len(parts) < 4:
        parts.append(0)
    v0, v1, v2, v3 = parts[:4]

    fixed = bytearray(52)
    struct.pack_into("<I", fixed, 0, 0xFEEF04BD)
    struct.pack_into("<I", fixed, 4, 0x00010000)
    struct.pack_into("<I", fixed, 8, (v0 << 16) | v1)
    struct.pack_into("<I", fixed, 12, (v2 << 16) | v3)
    fixed[16:24] = fixed[8:16]
    struct.pack_into("<I", fixed, 24, 0x3F)
    struct.pack_into("<I", fixed, 32, 0x00040004)
    struct.pack_into("<I", fixed, 36, 1)

    exe = f"{name}.exe"
    strings = [
        ("FileDescription", name),
        ("FileVersion", version_str),
        ("InternalName", exe),
        ("OriginalFilename", exe),
        ("ProductName", name),
        ("ProductVersion", version_str),
        ("MyGoIdentifier", identifier),
    ]
    str_nodes = []
    for k, val in strings:
        if not val:
            continue
        raw = (val + "\x00").encode("utf-16le")
        str_nodes.append(encode_ver_node(k, True, raw, len(val) + 1))

    lang_key = f"{LANG_EN_US:04x}04b0"
    table = encode_ver_node(lang_key, True, b"", 0, str_nodes)
    sfi = encode_ver_node("StringFileInfo", True, b"", 0, [table])

    trans = struct.pack("<HH", LANG_EN_US, 0x04B0)
    vfi = encode_ver_node("VarFileInfo", True, b"", 0, [encode_ver_node("Translation", False, trans, len(trans))])

    return encode_ver_node("VS_VERSION_INFO", False, bytes(fixed), len(fixed), [sfi, vfi])


def build_coff_rsrc(res_map: dict, machine=0x8664, reloc_type=0x0003) -> bytes:
    types = sorted(res_map.keys())
    dir_size = lambda n: 16 + 8 * n

    size = dir_size(len(types))
    count = 0
    for t in types:
        ids = res_map[t]
        size += dir_size(len(ids)) + len(ids) * dir_size(1)
        count += len(ids)

    entries_at = size
    data_at = entries_at + 16 * count
    raw = bytearray(data_at)
    relocs = []
    data = bytearray()

    def set_dir(at, n):
        struct.pack_into("<H", raw, at + 14, n)

    set_dir(0, len(types))
    nxt = dir_size(len(types))
    entry = entries_at

    for i, t in enumerate(types):
        struct.pack_into("<II", raw, 16 + 8 * i, t, nxt | 0x80000000)
        ids = sorted(res_map[t].keys())
        id_dir = nxt
        set_dir(id_dir, len(ids))
        nxt += dir_size(len(ids))
        for j, rid in enumerate(ids):
            struct.pack_into("<II", raw, id_dir + 16 + 8 * j, rid, nxt | 0x80000000)
            set_dir(nxt, 1)
            struct.pack_into("<II", raw, nxt + 16, LANG_EN_US, entry)
            nxt += dir_size(1)

            while len(data) % 8 != 0:
                data.append(0)
            payload = res_map[t][rid]
            struct.pack_into("<II", raw, entry, data_at + len(data), len(payload))
            relocs.append(entry)
            entry += 16
            data.extend(payload)

    raw.extend(data)
    while len(raw) % 4 != 0:
        raw.append(0)

    header_size = 20
    sec_header_size = 40
    raw_at = header_size + sec_header_size
    reloc_at = raw_at + len(raw)
    symbols_at = reloc_at + 10 * len(relocs)

    out = bytearray()
    out.extend(struct.pack("<HHIIIHH", machine, 1, 0, symbols_at, 1, 0, 0))
    out.extend(
        struct.pack(
            "<8sIIIIIIHHI",
            b".rsrc\x00\x00\x00",
            0,
            0,
            len(raw),
            raw_at,
            reloc_at,
            0,
            len(relocs),
            0,
            0x40000040,
        )
    )
    out.extend(raw)
    for r in relocs:
        out.extend(struct.pack("<IIH", r, 0, reloc_type))
    out.extend(b".rsrc\x00\x00\x00")
    out.extend(struct.pack("<IHHBB", 0, 1, 0, 3, 0))
    out.extend(struct.pack("<I", 4))
    return bytes(out)


def main():
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    cfg = json.load(open(os.path.join(root, "mygo.json"), encoding="utf-8"))
    name = cfg.get("name", "Intercut")
    identifier = cfg.get("identifier", "com.azurenigmas.intercut")
    version = cfg.get("version", "0.1.0")

    ico_path = os.path.join(root, "resources", "icon.ico")
    entries = parse_ico(open(ico_path, "rb").read())

    rt_icons = {}
    grp = bytearray(struct.pack("<HHH", 0, 1, len(entries)))
    for idx, (w, h, color_count, resv, planes, bpp, img) in enumerate(entries, start=1):
        rt_icons[idx] = img
        grp.extend(struct.pack("<BBBBHHIH", w, h, color_count, resv, planes, bpp, len(img), idx))

    res_map = {
        RT_ICON: rt_icons,
        RT_GROUP_ICON: {1: bytes(grp)},
        RT_VERSION: {1: build_version_info(name, identifier, version)},
        RT_MANIFEST: {1: build_manifest(identifier)},
    }

    syso = build_coff_rsrc(res_map)
    out_path = os.path.join(root, "cmd", "intercut", "rsrc_windows_amd64.syso")
    with open(out_path, "wb") as f:
        f.write(syso)
    print(f"WROTE {out_path} ({len(syso)} bytes, {len(entries)} icon frames)")


if __name__ == "__main__":
    main()
