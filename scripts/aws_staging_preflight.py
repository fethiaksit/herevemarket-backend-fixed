#!/usr/bin/env python3
"""Read-only disk/container audit. Never print Config.Env or credential values."""
import json
import shutil
import subprocess
from urllib.parse import urlsplit


def docker_json(*args):
    result = subprocess.run(["docker", *args], capture_output=True, text=True, timeout=20)
    if result.returncode:
        return None
    try:
        return json.loads(result.stdout)
    except ValueError:
        return None


def mongo_target(environment, test_hosts):
    values = dict(item.split("=", 1) for item in environment if "=" in item)
    raw = values.get("MONGO_URI", "")
    if not raw:
        return {"runtime_environment_verified": False, "reason": "MONGO_URI absent from container environment; in-container dotenv not inspected"}
    try:
        uri = urlsplit(raw)
        host = uri.hostname
        if uri.scheme != "mongodb" or not host or "," in uri.netloc:
            return {"runtime_environment_verified": False, "reason": "URI format requires manual verification"}
        return {"runtime_environment_verified": True, "declared_endpoint_is_test_container": host in test_hosts,
                "host": host, "database": values.get("DB_NAME") or "heremarket"}
    except ValueError:
        return {"runtime_environment_verified": False, "reason": "URI format requires manual verification"}


def main():
    disk = shutil.disk_usage("/")
    report = {"read_only": True, "disk": {"total_bytes": disk.total, "free_bytes": disk.free,
              "used_percent": round(disk.used / disk.total * 100, 1)}, "containers": {}}
    names = ["herevemarket-backend", "herevemarket-backend-test", "herevemarket-mongo-test"]
    hosts = {"herevemarket-mongo-test"}
    records = {}
    for name in names:
        value = docker_json("inspect", name)
        if value:
            records[name] = value[0]
    mongo = records.get("herevemarket-mongo-test", {})
    for network in mongo.get("NetworkSettings", {}).get("Networks", {}).values():
        hosts.update(filter(None, [network.get("IPAddress"), *(network.get("Aliases") or [])]))
    for name, value in records.items():
        row = {"running": value.get("State", {}).get("Running"), "image_id": value.get("Image"),
               "ports": value.get("NetworkSettings", {}).get("Ports")}
        if name == "herevemarket-backend-test":
            row["mongo_declaration"] = mongo_target(value.get("Config", {}).get("Env") or [], hosts)
        report["containers"][name] = row
    result = subprocess.run(["docker", "system", "df"], capture_output=True, text=True, timeout=20)
    report["docker_disk_usage"] = result.stdout.strip() if result.returncode == 0 else "unavailable"
    report["activation_ready"] = False
    report["note"] = "Declared endpoint is not a live connection proof. No build, migration, restart, deletion or DB write was performed."
    print(json.dumps(report, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    try:
        main()
    except (OSError, subprocess.TimeoutExpired):
        raise SystemExit("Preflight could not complete; command output and environment were suppressed.")
