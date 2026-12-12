#!/usr/bin/env python3
"""Write scripts/oracle_suites/pets_net.json: `hermes pets list` / `install` against a mocked petdex
(testdata/pets/mock_sitecustomize.py). Record with scripts/oracle_home_cases.py as usual."""
import json

SITE = open("testdata/pets/mock_sitecustomize.py", encoding="utf-8").read()
HOSTS = ["petdex.dev", "assets.petdex.dev", "pub-petdex.r2.dev", "evil.example"]
MANIFEST = "https://petdex.dev/api/manifest"
R2 = "https://pub-petdex.r2.dev/manifest.json"
A = "https://assets.petdex.dev/pets"
ENV = {"PYTHONPATH": "u/.hermes/mock"}
W = ["config.yaml", "tree:pets"]


def entry(slug, name=None, ext="webp", pet_json=True, host=A, **extra):
    e = {"slug": slug, "kind": "pet", "submittedBy": "TESTONLY-user", "spritesheetUrl": f"{host}/{slug}/sprite.{ext}"}
    if name is not None:
        e["displayName"] = name
    if pet_json:
        e["petJsonUrl"] = f"{host}/{slug}/pet.json"
    e.update(extra)
    return e


BASE_PETS = [entry("boba", "Boba"), entry("mochi", "Mochi Cat", ext="png", pet_json=False),
             entry(" zed ", None, kind=""), {"slug": "nosheet", "displayName": "No Sheet"}, "not-a-dict",
             entry("Taro", "Taro ☕", petJsonUrl="https://evil.example/taro/pet.json"),
             entry("evil", "Evil", host="https://evil.example/pets"), entry("gone", "Gone")]


def routes(pets=None, manifest=None, extra=None):
    urls = {MANIFEST: {"status": 307, "headers": {"location": R2}}}
    urls[R2] = manifest if manifest is not None else {"json": {"generatedAt": "2026-01-01", "total": 1, "pets": pets if pets is not None else BASE_PETS}}
    urls[f"{A}/boba/sprite.webp"] = {"file": "codex.webp", "headers": {"content-type": "image/webp"}}
    urls[f"{A}/boba/pet.json"] = {"json": {"displayName": "Boba Tea ☕", "spritesheetPath": "old.webp", "id": "boba-upstream",
                                           "tags": ["tea", 1, 2.5, None, True, {"nested": {}}], "empty": []}}
    urls[f"{A}/mochi/sprite.png"] = {"file": "legacy.png"}
    urls[f"{A}/zed/sprite.webp"] = {"file": "legacy.webp"}
    urls[f"{A}/Taro/sprite.webp"] = {"file": "legacy.webp"}
    urls[f"{A}/gone/sprite.webp"] = {"status": 404, "text": "missing"}
    urls[f"{A}/gone/pet.json"] = {"json": {"displayName": "never fetched"}}
    urls.update(extra or {})
    return json.dumps({"hosts": HOSTS, "urls": urls}, indent=1, ensure_ascii=False)


def C(name, steps, files=None, r=None):
    f = {"mock/sitecustomize.py": SITE, "mock/routes.json": r or routes()}
    f.update(files or {})
    return {"name": name, "files": f, "copy": {"mock/codex.webp": "testdata/pets/codex.webp", "mock/legacy.png": "testdata/pets/legacy.png",
                                               "mock/legacy.webp": "testdata/pets/legacy.webp"},
            "stderr": True, "watch": W, "steps": steps}


def S(*argv, stdin=""):
    return {"argv": list(argv), "stdin": stdin, "env": ENV}


boba_installed = {"pets/boba/pet.json": '{"displayName": "Boba"}', "pets/boba/spritesheet.webp": "x"}
active = {"config.yaml": "display:\n  pet:\n    enabled: true\n    slug: boba\n"}
many = [entry(f"pet{i:02d}", f"Pet {i}") for i in range(45)]
cases = [
    C("list_gallery", [S("pets", "list"), S("pets", "list", "  BO "), S("pets", "list", "cat"), S("pets", "list", "--limit", "2"),
                       S("pets", "list", "--limit", "0"), S("pets", "list", "--limit", "-1"), S("pets", "list", "nomatch")], boba_installed),
    C("list_overflow", [S("pets", "list"), S("pets", "list", "pet0"), S("pets", "list", "--limit", "44")], r=routes(pets=many)),
    C("list_manifest_500", [S("pets", "list")], r=routes(manifest={"status": 500, "text": "boom"})),
    C("list_manifest_404", [S("pets", "list")], r=routes(manifest={"status": 404})),
    C("list_manifest_not_json", [S("pets", "list")], r=routes(manifest={"text": "<html>nope</html>"})),
    C("list_manifest_empty_body", [S("pets", "list")], r=routes(manifest={"text": ""})),
    C("list_manifest_no_pets", [S("pets", "list")], r=routes(manifest={"json": {"total": 0}})),
    C("list_manifest_pets_not_list", [S("pets", "list")], r=routes(manifest={"json": {"pets": {"boba": 1}}})),
    C("list_manifest_array", [S("pets", "list")], r=routes(manifest={"json": [1, 2]})),
    C("install_webp_with_upstream_pet_json", [S("pets", "install", "boba"), S("pets", "list", "--installed"), S("pets", "doctor"), S("pets", "list", "boba")]),
    C("install_png_without_pet_json", [S("pets", "install", "mochi")]),
    C("install_no_display_name", [S("pets", "install", "zed")]),
    C("install_case_insensitive", [S("pets", "install", "taro"), S("pets", "install", "TARO")]),
    C("install_not_in_manifest", [S("pets", "install", "ghost"), S("pets", "install", "nosheet")]),
    C("install_non_petdex_host", [S("pets", "install", "evil")]),
    C("install_download_404", [S("pets", "install", "gone"), S("pets", "list", "--installed")]),
    C("install_manifest_500", [S("pets", "install", "boba")], r=routes(manifest={"status": 500})),
    C("install_while_active", [S("pets", "install", "mochi"), S("pets", "install", "zed", "--select")], {**boba_installed, **active}),
    C("install_force", [S("pets", "install", "boba", "--force")], {**boba_installed, **active}),
    C("install_pet_json_404", [S("pets", "install", "boba")], r=routes(extra={f"{A}/boba/pet.json": {"status": 404}})),
    C("install_pet_json_not_object", [S("pets", "install", "boba")], r=routes(extra={f"{A}/boba/pet.json": {"json": ["x"]}})),
    C("install_pet_json_not_json", [S("pets", "install", "boba")], r=routes(extra={f"{A}/boba/pet.json": {"text": "nope"}})),
    C("install_query_string_png", [S("pets", "install", "qs")],
      r=routes(pets=[{"slug": "qs", "displayName": "QS", "spritesheetUrl": f"{A}/qs/sheet.PNG?v=2"}],
               extra={f"{A}/qs/sheet.PNG?v=2": {"file": "legacy.png"}})),
    C("install_redirected_asset", [S("pets", "install", "hop")],
      r=routes(pets=[{"slug": "hop", "displayName": "Hop", "spritesheetUrl": f"{A}/hop/a.webp"}],
               extra={f"{A}/hop/a.webp": {"status": 302, "headers": {"location": f"{A}/hop/b.webp"}}, f"{A}/hop/b.webp": {"file": "legacy.webp"}})),
    C("install_redirect_to_unresolvable", [S("pets", "install", "hop")],
      r=routes(pets=[{"slug": "hop", "displayName": "Hop", "spritesheetUrl": f"{A}/hop/a.webp"}],
               extra={f"{A}/hop/a.webp": {"status": 302, "headers": {"location": "https://assets.petdex.dev/pets/hop/c.webp"}}})),
]
json.dump({"cases": cases}, open("scripts/oracle_suites/pets_net.json", "w"), indent=1, ensure_ascii=False)
print(len(cases))
