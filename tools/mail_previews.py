"""Generate mail preview exceptions using installed client metadata only.

python tools/mail_previews.py <rf4_x64_Data> --write --keys bin/mail-resource-keys.json
"""
import argparse
import collections
import json
from pathlib import Path
import sqlite3

import UnityPy

ROOT = Path(__file__).resolve().parents[1]
OUTPUT = ROOT / "internal/gameserver/assets/mail_previews.json"
STATIC = ROOT / "server_data/static.sqlite3"

# Only used when neither the item's own preview nor its definition resolves.
COMPONENT = {
    3: "rodblank_l", 4: "rodhandle_l", 5: "rodrings_l", 6: "reelmech_l",
    7: "bearing_l", 8: "coilshp_l", 9: "fric_l", 12: "hook_l",
    14: "furniture_s", 15: "wireline_s", 17: "lure_l", 34: "reelmech_l",
    36: "rodblank_l", 48: "reelmech_l", 49: "reelmech_l", 50: "reelmech_l",
    51: "reelmech_l", 52: "reelmech_l", 53: "reelmech_l", 54: "reelmech_l",
    56: "rodblank_l", 64: "oil_l", 65: "transmission_l", 66: "sparkplug_l",
    67: "fuelfilter_l", 68: "propeller_l", 69: "wireline_s", 70: "wireline_s",
    81: "reelengine_l",
}
SHARED = {78: "card_noname", 79: "rod_pod", 82: "card_noname"}
VARIANTS = {
    "camp_lamp_03g": "camp_lamp_03",
    "mc_new_pack_b6": "mc_pack_6", "mc_new_pack_c6": "mc_pack_6",
    "mc_new_sleeve_c6": "mc_pack_6",
    "pb_d_choc_pack10_g": "pb_d_choc_pack10g",
    "pb_m_choc_pack10_g": "pb_m_choc_pack10g",
    "kvarta_bot": "kvas_bottle", "kvarta_bot_g": "kvas_bottle",
    "box_sea_baits": "box_baits_01",
}
GENERIC = "gift_bag_1"


def resolve(item, category, asset, base, previews):
    for key, source in [(asset, "asset"), (item, "item"), (base, "base")]:
        if key and key.lower() in previews:
            return key, source
    if category == 76 and item.endswith("_house"):
        return item.removesuffix("_house"), "location"
    if item.endswith("_g") and item[:-2].lower() in previews:
        return item[:-2], "variant"
    if item in VARIANTS:
        return VARIANTS[item], "variant"
    if category in COMPONENT:
        return "components/preview_" + COMPONENT[category], "component"
    if category in SHARED:
        return SHARED[category], "shared"
    return GENERIC, "generic"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("data", type=Path)
    parser.add_argument("--write", action="store_true")
    parser.add_argument("--keys", type=Path, help="optional local index for TestMailPreviewCatalog")
    args = parser.parse_args()
    env = UnityPy.load(str(args.data / "globalgamemanagers"))
    previews = {
        key.removeprefix("previews/").lower()
        for obj in env.objects if obj.type.name == "ResourceManager"
        for key, value in obj.read().m_Container
        if key.startswith("previews/") and value.type.name == "Texture2D"
    }
    if not previews:
        raise SystemExit("No preview textures in client index")
    counts = collections.Counter()
    exceptions = collections.defaultdict(list)
    with sqlite3.connect(STATIC.as_uri() + "?mode=ro", uri=True) as db:
        for item, category, raw in db.execute(
            "SELECT item_id,category,attrs_json FROM item_def ORDER BY item_id"
        ):
            attrs = json.loads(raw or "{}")
            asset = attrs.get("icjbboidfga")
            key, source = resolve(item, category, asset, attrs.get("chfafilgifj"), previews)
            if key.lower() not in previews:
                raise SystemExit(f"Missing preview for {item}: {key}")
            counts[source] += 1
            if key != (asset or item):
                exceptions[key].append(item)
    print(dict(counts), "total", sum(counts.values()))
    if not counts or counts["generic"] == sum(counts.values()):
        raise SystemExit("No matching client previews")
    if args.keys:
        args.keys.write_text(json.dumps(sorted(previews)), encoding="utf-8")
    generated = json.dumps(exceptions, sort_keys=True, indent=2) + "\n"
    if args.write:
        OUTPUT.write_text(generated, encoding="utf-8")
    elif OUTPUT.read_text(encoding="utf-8") != generated:
        raise SystemExit("Preview exceptions changed; review before using --write")


if __name__ == "__main__":
    main()
