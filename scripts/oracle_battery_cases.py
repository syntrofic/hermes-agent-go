#!/usr/bin/env python3
"""Record official agent.battery + psutil Linux sensors_battery over fixture sysfs trees (lane 08).

Points psutil._pslinux.POWER_SUPPLY_PATH at each case's tree and records the system.battery
result body official tui_gateway builds from it. Usage:
oracle/venv/bin/python scripts/oracle_battery_cases.py <src-hermes> <out.json>
"""
import json, os, sys, tempfile
SRC, OUT = sys.argv[1:3]
sys.path.insert(0, SRC)
import psutil._pslinux as L
from agent import battery

CASES = [
    ("capacity_discharging", {"BAT0/capacity": "40\n", "BAT0/status": "Discharging\n"}),
    ("capacity_ac_online", {"BAT0/capacity": "77\n", "AC/online": "1\n"}),
    ("ac0_offline", {"BAT0/capacity": "15\n", "AC0/online": "0\n"}),
    ("energy_ratio_half_even", {"BAT0/energy_now": "625\n", "BAT0/energy_full": "1000\n"}),
    ("charge_ratio", {"BAT0/charge_now": "7\n", "BAT0/charge_full": "9\n", "BAT0/status": "Charging\n"}),
    ("min_battery_name", {"BAT1/capacity": "40\n", "BAT0/energy_now": "125\n", "BAT0/energy_full": "1000\n"}),
    ("battery_named_dir", {"hidpp_battery_0/capacity": "5\n", "hidpp_battery_0/status": "Discharging\n"}),
    ("full_status", {"BAT0/capacity": "100\n", "BAT0/status": "Full\n"}),
    ("unknown_status", {"BAT0/capacity": "9\n", "BAT0/status": "Not charging\n"}),
    ("no_capacity", {"BAT0/status": "Full\n"}),
    ("zero_full", {"BAT0/energy_now": "5\n", "BAT0/energy_full": "0\n"}),
    ("over_100", {"BAT0/energy_now": "1200\n", "BAT0/energy_full": "1000\n"}),
    ("no_battery", {"AC/online": "1\n"}),
    ("missing_root", None),
]
out = []
for name, files in CASES:
    with tempfile.TemporaryDirectory() as tmp:
        root = os.path.join(tmp, "ps")
        if files is not None:
            os.makedirs(root)
            for rel, text in files.items():
                p = os.path.join(root, rel)
                os.makedirs(os.path.dirname(p), exist_ok=True)
                open(p, "w").write(text)
        L.POWER_SUPPLY_PATH = root
        battery.clear_cache()
        try:
            b = battery.read_battery(use_cache=False)
            res = {"available": b.available, "percent": b.percent, "plugged": b.plugged,
                   "category": battery.battery_category(b)}
        except Exception:
            res = {"available": False, "percent": None, "plugged": None, "category": "dim"}
        out.append({"name": name, "files": files, "result": res})
json.dump(out, open(OUT, "w"), indent=1)
print(len(out), "cases ->", OUT)
