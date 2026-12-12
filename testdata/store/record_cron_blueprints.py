"""Generate the v0.23.6 embedded catalog and oracle form results, without plugins."""
import json
import os
import sys
from pathlib import Path

sys.path.insert(0, os.environ["HERMES_SRC"])
from cron import blueprint_catalog as catalog
from cron.scheduler_delivery import _iter_home_target_platforms, _resolve_home_env_var

dst = Path(__file__).resolve().parents[2] / "internal" / "server"
records, fixtures = [], []
for b in catalog.CATALOG:
    records.append(dict(entry=catalog.blueprint_catalog_entry(b), schedule=b.schedule_template,
                        prompt=b.prompt_template, skills=b.skills, deliver=b.deliver_default))
    values = {s.name: (s.options[0] if s.options else "notes") for s in b.slots
              if not s.optional and s.default in (None, "")}
    if "schedule" in values:
        values["schedule"] = "every 2h"
    try:
        outcome = dict(expected=catalog.fill_blueprint(b,values))
    except catalog.BlueprintFillError as err:
        outcome = dict(error=str(err))
    fixtures.append(dict(blueprint=b.key,values=values,**outcome))
platforms = [dict(name=n, key=_resolve_home_env_var(n)) for n in _iter_home_target_platforms()]
(dst / "cron_blueprints.json").write_text(json.dumps(dict(blueprints=records, platforms=platforms,
    weekdays=catalog.WEEKDAY_PRESETS,days=catalog._DAY_TO_DOW),ensure_ascii=False,indent=2)+"\n")
(dst / "testdata" / "cron_blueprints.json").write_text(json.dumps(fixtures,ensure_ascii=False,indent=2)+"\n")
