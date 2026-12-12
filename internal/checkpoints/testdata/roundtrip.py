"""Only run from TestCheckpointInterop in a fresh temporary test directory."""
import os
import sys
import subprocess
from pathlib import Path
src = Path(os.environ["HERMES_SRC"])
assert subprocess.check_output(["git", "-C", src, "rev-parse", "HEAD"], text=True).strip() == "a6d60eda2aa6d0bf59189a79647ca8e35600a141"
sys.path.insert(0, str(src))
from agent.checkpoints.manager import CheckpointManager
cwd = str(Path(sys.argv[1]).resolve())
assert (Path(cwd) / "tracked.txt").read_text() == "edited\n"
assert Path(cwd).parent == Path(os.environ["HERMES_HOME"]).resolve().parent
m = CheckpointManager(enabled=True)
rows = m.list_checkpoints(cwd)
assert len(rows) == 1 and rows[0]["reason"] == "Go baseline", rows
result = m.diff(cwd, rows[0]["hash"])
assert result["success"] and "+edited" in result["diff"], result
assert m.ensure_checkpoint(cwd, "Python baseline")
print("Python read Go checkpoint and saved another revision")
