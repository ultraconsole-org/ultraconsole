#!/usr/bin/env python3
"""Sube los binarios a VirusTotal, espera el análisis y escribe un JSON con el resultado de cada uno."""
import hashlib, json, os, sys, time, urllib.request, urllib.error, uuid

API = "https://www.virustotal.com/api/v3"
KEY = os.environ.get("VT_API_KEY", "")


def call(method, url, data=None, headers=None):
    h = {"x-apikey": KEY, "accept": "application/json"}
    h.update(headers or {})
    req = urllib.request.Request(url if url.startswith("http") else API + url, data=data, method=method, headers=h)
    for attempt in range(6):
        try:
            with urllib.request.urlopen(req, timeout=300) as r:
                return json.load(r)
        except urllib.error.HTTPError as e:
            if e.code == 404:
                return None
            if e.code in (429, 500, 502, 503) and attempt < 5:
                time.sleep(30)  # la API gratuita admite 4 consultas por minuto
                continue
            raise


def upload(path):
    up = call("GET", "/files/upload_url")["data"]
    boundary = uuid.uuid4().hex
    name = os.path.basename(path)
    with open(path, "rb") as f:
        body = (f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"{name}\"\r\n"
                "Content-Type: application/octet-stream\r\n\r\n").encode() + f.read() + f"\r\n--{boundary}--\r\n".encode()
    return call("POST", up, body, {"content-type": f"multipart/form-data; boundary={boundary}"})["data"]["id"]


def scan(path):
    sha = hashlib.sha256(open(path, "rb").read()).hexdigest()
    analysis = upload(path)
    deadline = time.time() + 20 * 60
    while time.time() < deadline:
        time.sleep(20)
        a = call("GET", f"/analyses/{analysis}")
        if a and a["data"]["attributes"]["status"] == "completed":
            break
    else:
        raise SystemExit(f"VirusTotal no terminó de analizar {path} en 20 minutos")
    time.sleep(15)
    f = call("GET", f"/files/{sha}")
    attrs = (f or a)["data"]["attributes"]
    stats = attrs.get("last_analysis_stats") or a["data"]["attributes"]["stats"]
    results = attrs.get("last_analysis_results") or a["data"]["attributes"].get("results") or {}
    flagged = sorted(
        ({"engine": k, "category": v.get("category"), "result": v.get("result")} for k, v in results.items() if v.get("category") in ("malicious", "suspicious")),
        key=lambda x: x["engine"],
    )
    return {
        "file": os.path.basename(path),
        "sha256": sha,
        "url": f"https://www.virustotal.com/gui/file/{sha}",
        "analysis": analysis,
        "stats": stats,
        "flagged": flagged,
        "engines": sum(v for k, v in stats.items() if k in ("malicious", "suspicious", "undetected", "harmless")),
    }


if not KEY:
    json.dump({"skipped": "falta el secreto VIRUSTOTAL_API_KEY"}, sys.stdout)
    sys.exit(0)
json.dump({"results": [scan(p) for p in sys.argv[1:]]}, sys.stdout, indent=2)
