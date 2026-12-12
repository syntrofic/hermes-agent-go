#!/usr/bin/env python3
"""Record web Git requests against a deterministic local repository from v0.23.6."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
src = Path(os.environ.get("HERMES_SRC", ROOT / "src-hermes")).resolve()
if subprocess.check_output(["git", "-C", src, "rev-parse", "HEAD"], text=True).strip() != "a6d60eda2aa6d0bf59189a79647ca8e35600a141":
    raise SystemExit("Expected Hermes v0.23.6")
with tempfile.TemporaryDirectory() as d:
    repo=Path(d)/"repo"
    repo.mkdir()
    os.chdir(repo)
    os.environ.update(HOME=d, HERMES_HOME=str(Path(d) / ".hermes"), HERMES_LANG="en")
    sys.path.insert(0, str(src))
    from hermes_cli import web_git as g
    cwd=str(Path.cwd())
    os.environ.update(GIT_CONFIG_NOSYSTEM="1",GIT_CONFIG_GLOBAL=os.devnull,
        GIT_AUTHOR_DATE="2025-01-01T00:00:00Z",GIT_COMMITTER_DATE="2025-01-01T00:00:00Z")
    def run(*args):
        subprocess.run(["git",*args],check=True,stdout=subprocess.DEVNULL)
    run("init","-q","-b","main")
    run("config","user.name","Fixture")
    run("config","user.email","fixture@example.invalid")
    Path("tracked.txt").write_text("before\n")
    Path("staged.txt").write_text("before\n")
    run("add","-A")
    run("commit","-qm","Initial")
    run("switch","-qc","topic")
    Path("tracked.txt").write_text("after\n")
    Path("staged.txt").write_text("staged\nsecond\n")
    run("add","staged.txt")
    Path("new file.txt").write_text("one\ntwo")
    result={
      "status":g.repo_status(cwd),
      "branches":{"branches":g.branch_list(cwd)},
      "base-branches":{"branches":g.base_branch_list(cwd)},
      "worktrees":{"worktrees":g.worktree_list(cwd)},
      "review/list":g.review_list(cwd,"uncommitted",None),
      "review/list?scope=lastTurn&base=HEAD":g.review_list(cwd,"lastTurn","HEAD"),
      "review/list?scope=branch":g.review_list(cwd,"branch",None),
      "review/diff?file=tracked.txt":{"diff":g.review_diff(cwd,cwd+"/tracked.txt","uncommitted",None,False)},
      "review/diff?file=staged.txt&staged=true":{"diff":g.review_diff(cwd,cwd+"/staged.txt","uncommitted",None,True)},
      "file-diff?file=tracked.txt":{"diff":g.file_diff_vs_head(cwd,cwd+"/tracked.txt")},
      "review/commit-context":g.review_commit_context(cwd),
      "review/rev-parse":{"sha":g.review_rev_parse(cwd,None)},
    }
    p=ROOT / 'internal/server/testdata/git_dashboard.json'
    data=json.dumps(result,ensure_ascii=False,indent=1,sort_keys=True).replace(cwd,"<cwd>")+"\n"
    if '--check' in sys.argv:
        if p.read_text()!=data:raise SystemExit(f"Drift in {p}")
    else:
        p.write_text(data)
    print(len(result),"Git API responses")

    import contextlib
    import io
    from hermes_cli.cli_commands_mixin import CLICommandsMixin
    os.environ["TERMINAL_CWD"] = cwd
    cli = CLICommandsMixin()
    outputs = {}
    for cmd in ["/diff", "/diff --stat", "/diff --cached", "/diff staged --stat",
                "/diff all", "/diff head stat", "/diff tracked.txt",
                '/diff "new file.txt"', "/diff session"]:
        text = io.StringIO()
        with contextlib.redirect_stdout(text):
            cli._handle_diff_command(cmd)
        outputs[cmd] = text.getvalue()
    p = ROOT / "internal/slash/testdata/working_diff.json"
    data = json.dumps(outputs, ensure_ascii=False, indent=1, sort_keys=True) + "\n"
    if '--check' in sys.argv:
        if p.read_text() != data:
            raise SystemExit(f"Drift in {p}")
    else:
        p.write_text(data)
    print(len(outputs), "terminal diff responses")
