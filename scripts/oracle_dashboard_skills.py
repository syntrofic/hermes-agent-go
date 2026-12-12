"""Produce dashboard skill HTTP fixtures, offline, from pinned Hermes v0.23.6."""
import asyncio
import json
import os
import sys
import tempfile
from pathlib import Path
from unittest.mock import patch

src = Path(os.environ["HERMES_SRC"])
sys.path.insert(0, str(src))
repo = Path(__file__).resolve().parents[1]
md = "---\nname: office\ndescription: Office note\ntags: [docs, fixture]\n---\n# Demo\nKeep local notes organized.\n"
with tempfile.TemporaryDirectory() as home, patch.dict(os.environ, {
    "HOME": home, "HERMES_HOME":home, "NO_COLOR":"1", "HERMES_DISABLE_LAZY_INSTALLS":"1",
    "HERMES_OPTIONAL_SKILLS":home+"/optional-skills"},clear=True), \
    patch("socket.socket.connect", side_effect=AssertionError("offline")), \
    patch("socket.getaddrinfo", side_effect=AssertionError("offline")):
    folder = Path(home, "optional-skills", "docs", "office")
    folder.mkdir(parents=True)
    (folder / "SKILL.md").write_text(md)
    (folder / "notes.txt").write_text("a note")
    from hermes_cli.web_routers import skills as s
    from tools.skills_hub_official import OptionalSkillSource
    from tools import skills_hub_search
    from tools import skillevaluator_scan
    from fastapi import HTTPException
    rows = []
    async def record(verb, path, fn, obj=None):
        try:
            out = await fn
            status = 200
        except HTTPException as e:
            out = {"detail":e.detail}
            status = e.status_code
        rows.append(dict(method=verb,path="/api/skills"+path,body=obj.model_dump(exclude_none=True) if obj else None,status=status,out=out))

    async def suite():
        name = "desk-notes"
        content = md.replace("office",name)
        lock = s.SkillLock(name=name,locked=True)
        await record("GET","",s.get_skills())
        await record("GET","/content?name="+name,s.get_skill_content(name))
        await record("PUT","/lock",s.lock_skill(lock),lock)
        create = s.SkillCreate(name=name,content=content,category="personal")
        await record("POST","",s.create_skill(create),create)
        await record("GET","",s.get_skills())
        await record("GET","/content?name="+name,s.get_skill_content(name))
        await record("PUT","/lock",s.lock_skill(lock),lock)
        toggle = s.SkillToggle(name=name,enabled=False)
        await record("PUT","/toggle",s.toggle_skill(toggle),toggle)
        await record("GET","",s.get_skills())
        edit = s.SkillContentUpdate(name=name,content=content+"Extra.\n")
        await record("PUT","/content",s.update_skill_content(edit),edit)
        await record("GET","/content?name="+name,s.get_skill_content(name))
        lock.locked = False
        await record("PUT","/lock",s.lock_skill(lock),lock)
        toggle.enabled = True
        await record("PUT","/toggle",s.toggle_skill(toggle),toggle)
        await record("GET","",s.get_skills())
        await record("GET","/hub/official",s.list_official_skills())
        await record("GET","/hub/updates",s.list_skill_hub_updates())
        await record("GET","/hub/search",s.search_skills_hub())
        await record("GET","/hub/search?q=note&source=official",s.search_skills_hub(q="note",source="official"))
        await record("GET","/hub/preview",s.preview_skill_hub())
        ident = "official/docs/office"
        await record("GET","/hub/preview?identifier="+ident,s.preview_skill_hub(ident))
        await record("GET","/hub/scan?identifier="+ident,s.scan_skill_hub(ident))

    with patch.object(skills_hub_search,"create_source_router",side_effect=lambda **kwargs:[OptionalSkillSource()]), \
         patch.object(skillevaluator_scan,"tier1_advisory_enabled",return_value=False), \
         patch.object(OptionalSkillSource,"_list_remote_skill_dirs",return_value={}):
        asyncio.run(suite())
    out = json.dumps(dict(md=md,rows=rows),indent=2,ensure_ascii=False).replace(home,"@HOME@")
    (repo / "internal/server/testdata/dashboard_skills.json").write_text(out+"\n")
