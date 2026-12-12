"""Record synthetic journey fixtures with the pinned upstream checkout and interpreter."""
import json, os, sys, tempfile
from pathlib import Path

sys.path.insert(0, os.environ["HERMES_SRC"])
out = Path(__file__).resolve().parent
files = {
    "skills/ops/alpha-task/SKILL.md": "---\nname: alpha-task\ndescription: First\ncategory: operations\nrelated_skills: [beta-task, absent]\n---\nAlpha\n",
    "skills/web/beta-task/SKILL.md": "---\nname: beta-task\ndescription: Second\nmetadata:\n  hermes:\n    category: web\n    related_skills: alpha-task\n---\nBeta\n",
    "skills/unused/SKILL.md": "---\nname: unused\ndescription: Third\n---\nUnused\n",
    "skills/.archive/archived/SKILL.md": "---\nname: archived\n---\nArchived\n",
    "skills/.usage.json": json.dumps({
        "alpha-task": {"created_by":"agent","use_count":3,"last_used_at":"2026-03-03T08:00:00+08:00"},
        "beta-task": {"created_by":"learn","pinned":True,"created_at":"1772832000.5"},
        "archived":{"use_count":4}
    }),
    "memories/MEMORY.md": "\ufeff## First\r\nalpha-task\r\n§\r\nSecond beta task",
    "memories/USER.md": "User preferences\n" + "甲" * 1200 + "end",
}
with tempfile.TemporaryDirectory() as tmp:
    os.environ.update(HERMES_HOME=tmp, HOME=tmp, COLUMNS="90", LINES="30", NO_COLOR="1",TERM="dumb")
    from agent.learning_graph import build_learning_graph
    from hermes_cli import journey
    import argparse, contextlib, io
    for name, text in files.items():
        p = Path(tmp, name)
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_bytes(text.encode())
        os.utime(p, (1773187200,1773187200))
    graph = build_learning_graph()
    from agent.learning_graph_render import render_frames
    rpc = render_frames(graph, cols=61,rows=14,frames=3)
    (out/"frames.json").write_text(json.dumps(rpc,ensure_ascii=False,indent=1)+"\n")
    frames={}
    for reveal in [1.0, 0.5]:
        buf=io.StringIO()
        with contextlib.redirect_stdout(buf):
            journey._cmd_show(argparse.Namespace(no_color=True, width=90, height=30, reveal=reveal))
        frames[str(reveal)]=buf.getvalue()
    (out/"journey.json").write_text(json.dumps(dict(files=files, graph=graph, frames=frames),indent=2,ensure_ascii=False)+"\n")
