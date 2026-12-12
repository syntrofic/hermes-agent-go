#!/usr/bin/env python3
"""Record official agent.battery.read_battery(use_cache=False) + format_battery over fake
/sys/class/power_supply trees (psutil's POWER_SUPPLY_PATH patched to a temp dir).
Usage: oracle/venv/bin/python scripts/oracle_battery_sysfs.py <src-hermes> <out.json>"""
import json, os, sys, tempfile
sys.path.insert(0, sys.argv[1])
import psutil._pslinux as pl
from agent import battery

CASES = [
    {"name": "no_supply_dir", "files": None},
    {"name": "empty", "files": {}},
    {"name": "ac_only", "files": {"AC/online": "1\n"}},
    {"name": "capacity_discharging", "files": {"BAT0/capacity": "82\n", "BAT0/status": "Discharging\n"}},
    {"name": "capacity_charging", "files": {"BAT0/capacity": "40\n", "BAT0/status": "Charging\n"}},
    {"name": "capacity_full", "files": {"BAT0/capacity": "100\n", "BAT0/status": "Full\n"}},
    {"name": "capacity_unknown_status", "files": {"BAT0/capacity": "7\n", "BAT0/status": "Unknown\n"}},
    {"name": "energy_ratio_half_even", "files": {"BAT0/energy_now": "125\n", "BAT0/energy_full": "1000\n"}},
    {"name": "charge_ratio", "files": {"BAT1/charge_now": "333\n", "BAT1/charge_full": "1000\n", "AC0/online": "0\n"}},
    {"name": "energy_full_zero", "files": {"BAT0/energy_now": "5\n", "BAT0/energy_full": "0\n", "BAT0/capacity": "60\n"}},
    {"name": "first_sorted_battery", "files": {"BAT1/capacity": "10\n", "BAT0/capacity": "90\n", "AC/online": "1\n"}},
    {"name": "named_battery", "files": {"hidpp_battery_0/capacity": "55\n"}},
    {"name": "no_capacity", "files": {"BAT0/status": "Charging\n"}},
    {"name": "over_100", "files": {"BAT0/energy_now": "1200\n", "BAT0/energy_full": "1000\n"}},
]
out = []
for c in CASES:
    with tempfile.TemporaryDirectory() as tmp:
        root = os.path.join(tmp, "power_supply")
        if c["files"] is not None:
            os.makedirs(root)
            for rel, text in c["files"].items():
                p = os.path.join(root, rel)
                os.makedirs(os.path.dirname(p), exist_ok=True)
                open(p, "w").write(text)
        pl.POWER_SUPPLY_PATH = root
        try:
            st = battery.read_battery(use_cache=False)
        except Exception as e:  # official read_battery swallows psutil errors itself
            st = battery.UNAVAILABLE
        out.append({"name": c["name"], "files": c["files"], "available": st.available, "percent": st.percent,
                    "plugged": st.plugged, "format": battery.format_battery(st)})
json.dump(out, open(sys.argv[2], "w"), indent=1, ensure_ascii=False)
print(len(out), "cases")
