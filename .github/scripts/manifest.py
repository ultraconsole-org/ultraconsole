#!/usr/bin/env python3
"""Arma manifest.json y las notas del release a partir de los binarios, los informes y los commits.

Sale con error si alguna revisión falla: en ese caso la versión no se publica."""
import json, os, re, subprocess, sys

out, reports = sys.argv[1], sys.argv[2]
E = os.environ
VERSION, BUILD, TAG, REPO = E["VERSION"], int(E["BUILD"]), E["TAG"], E["REPO"]
BASE = f"https://github.com/{REPO}"
DL = f"{BASE}/releases/download/{TAG}"


def rpath(name):
    return os.path.join(reports, name)


def read(name, default=None):
    try:
        with open(rpath(name), encoding="utf-8") as f:
            return f.read()
    except FileNotFoundError:
        return default


# ---------- Archivos ----------
sums = {}
for line in open(os.path.join(out, "SHA256SUMS")):
    h, name = line.split()
    sums[name.lstrip("*")] = h
assets = {}
for arch in ("amd64", "arm64"):
    name = f"ultraconsole-linux-{arch}"
    assets[f"linux-{arch}"] = {"name": name, "url": f"{DL}/{name}", "size": os.path.getsize(os.path.join(out, name)), "sha256": sums[name]}

# ---------- Cambios desde la versión anterior ----------
def git(*a):
    return subprocess.run(["git", *a], capture_output=True, text=True).stdout.strip()

prev = git("describe", "--tags", "--abbrev=0", "HEAD^") if git("tag") else ""
rng = f"{prev}..HEAD" if prev else "HEAD"
FIRST = not prev
TYPES = {"feat": "feature", "fix": "fix", "perf": "perf", "security": "security", "sec": "security"}
changes, breaking = [], []
for entry in git("log", rng, "--no-merges", "--format=%s%x1f%b%x1e").split("\x1e"):
    if not entry.strip():
        continue
    subject, _, body = entry.strip().partition("\x1f")
    m = re.match(r"^(\w+)(\([^)]*\))?(!)?:\s*(.+)$", subject)
    kind, text = ("other", subject)
    if m:
        kind, text = TYPES.get(m.group(1).lower(), "other"), m.group(4)
        if m.group(1).lower() in ("chore", "ci", "build", "docs", "style", "test", "refactor"):
            continue
    pr = re.search(r"\(#(\d+)\)\s*$", text)
    text = re.sub(r"\s*\(#\d+\)\s*$", "", text)
    change = {"type": kind, "text": text[:1].upper() + text[1:]}
    if pr:
        change["pr"] = int(pr.group(1))
    changes.append(change)
    if (m and m.group(3)) or "BREAKING CHANGE:" in body:
        b = re.search(r"BREAKING CHANGE:\s*(.+)", body)
        breaking.append(b.group(1).strip() if b else change["text"])
        change["type"] = "breaking"

if FIRST:
    changes, breaking = [{"type": "feature", "text": "First release."}], []

# ---------- Revisiones ----------
checks = []

sha_txt = read("sha256.txt", "")
sha_ok = sha_txt and all(l.endswith(": OK") for l in sha_txt.strip().splitlines())
checks.append({"name": "SHA-256", "status": "ok" if sha_ok else "fail",
               "summary": "SHA256SUMS verified on a different runner than the one that built it" if sha_ok else "SHA-256 checksums do not match across runners",
               "url": f"{DL}/report-sha256.txt", "report": "report-sha256.txt"})

gv_status = (read("govulncheck.status", "1") or "1").strip()
gv_txt = read("govulncheck.txt", "")
if gv_status == "0":
    gv = ("ok", "No known vulnerabilities reachable from the code or its dependencies")
elif gv_status == "3":
    n = len(set(re.findall(r"GO-\d{4}-\d+", gv_txt.split("informational")[0] if "informational" in gv_txt else gv_txt)))
    gv = ("fail", f"{n} reachable vulnerabilit{'y' if n == 1 else 'ies'}")
else:
    gv = ("fail", "govulncheck could not complete the analysis")
checks.append({"name": "govulncheck", "status": gv[0], "summary": gv[1], "url": f"{DL}/report-govulncheck.txt", "report": "report-govulncheck.txt"})

def trivy(name):
    data = json.loads(read(name, "{}") or "{}")
    sev, secrets, misconf = {}, 0, 0
    for res in data.get("Results") or []:
        for v in res.get("Vulnerabilities") or []:
            sev[v["Severity"]] = sev.get(v["Severity"], 0) + 1
        secrets += len(res.get("Secrets") or [])
        misconf += sum(1 for m in res.get("Misconfigurations") or [] if m.get("Status") == "FAIL" and m.get("Severity") in ("HIGH", "CRITICAL"))
    return sev, secrets, misconf

s1, sec1, mis1 = trivy("trivy-fs.json")
s2, sec2, mis2 = trivy("trivy-bin.json")
crit, high = s1.get("CRITICAL", 0) + s2.get("CRITICAL", 0), s1.get("HIGH", 0) + s2.get("HIGH", 0)
secrets, misconf = sec1 + sec2, mis1 + mis2
status = "fail" if secrets or crit else ("warn" if high or misconf else "ok")
summary = f"{secrets} secrets · {crit} critical vulnerabilities · {high} high · {misconf} insecure configurations"
ver = (read("trivy.version", "") or "").strip()
checks.append({"name": "Trivy", "status": status, "summary": summary + (f" ({ver})" if ver else ""),
               "url": f"{DL}/report-trivy-fs.json", "report": "report-trivy-fs.json"})

att = E.get("ATTESTATION_URL", "")
checks.append({"name": "Build provenance", "status": "ok" if att else "fail",
               "summary": "SLSA provenance signed by GitHub for both binaries and the source code", "url": att or None})

manifest = {
    "schema": 1, "version": VERSION, "build": BUILD, "commit": E["SHA"],
    "date": git("show", "-s", "--format=%cI", "HEAD"), "channel": "stable",
    "releaseUrl": f"{BASE}/releases/tag/{TAG}", "runUrl": E.get("RUN_URL"), "attestation": att or None,
    "breaking": breaking, "changes": changes, "assets": assets, "checks": checks,
}
manifest = {k: v for k, v in manifest.items() if v is not None}
for c in manifest["checks"]:
    for k in [k for k, v in c.items() if v is None]:
        del c[k]
with open(os.path.join(out, "manifest.json"), "w", encoding="utf-8") as f:
    json.dump(manifest, f, ensure_ascii=False, indent=2)

# ---------- Notas ----------
LABEL = {"breaking": "Breaking changes", "security": "Security", "feature": "New", "fix": "Fixes", "perf": "Performance", "other": "Other"}
ICON = {"ok": "✅", "warn": "⚠️", "fail": "❌", "skipped": "➖"}
n = [f"UltraConsole **{VERSION}** · commit [`{E['SHA'][:10]}`]({BASE}/commit/{E['SHA']})", ""]
if FIRST:
    n += ["First release of UltraConsole: a free, self-hosted panel to run Minecraft servers on Linux, on one machine or several.", "",
          "### Highlights", "",
          "- Create and manage Paper, Purpur, Folia, Spigot, Velocity and BungeeCord servers, with the right Java installed for each version.",
          "- Live console, file manager, plugins, worlds, datapacks, players, backups and scheduled tasks.",
          "- Proxy networks with Velocity or BungeeCord, and transfers between servers and machines.",
          "- Remote machines: install the agent on another VPS and manage it from the same panel.",
          "- Team accounts with roles and permissions enforced by the server, two-factor authentication and an audit log.",
          "- HTTPS with Let's Encrypt, behind a reverse proxy, or plain IP and port.",
          "- Update checks every 6 hours. Installing an update is always two commands you run yourself; the installer backs up and rolls back on failure.",
          "",
          "### Install", "",
          "```sh",
          f"curl -fLo ultraconsole {DL}/ultraconsole-linux-$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')",
          "chmod +x ultraconsole && sudo ./ultraconsole install",
          "```", ""]
if breaking:
    n += ["> [!WARNING]", "> This release has breaking changes. Read them before installing it.", ">"]
    n += [f"> - {b}" for b in breaking] + [""]
if not FIRST:
    for t in ("security", "feature", "fix", "perf", "other"):
        items = [c for c in changes if c["type"] == t]
        if items:
            n += [f"### {LABEL[t]}", ""] + [f"- {c['text']}" + (f" (#{c['pr']})" if c.get("pr") else "") for c in items] + [""]
    if not changes:
        n += ["No user-facing changes: internal maintenance.", ""]
n += ["### Checks", "", "| | Check | Result | Report |", "|---|---|---|---|"]
for c in checks:
    link = f"[view]({c['url']})" if c.get("url") else "—"
    n.append(f"| {ICON[c['status']]} | {c['name']} | {c['summary']} | {link} |")
n += ["", f"All of this ran in [this GitHub Actions build]({E.get('RUN_URL')}).", "", "### Files", "", "| File | SHA-256 |", "|---|---|"]
n += [f"| `{name}` | `{h}` |" for name, h in sorted(sums.items())]
n += ["", "### Verify", "", "```sh",
      "sha256sum -c SHA256SUMS --ignore-missing",
      f"gh attestation verify ultraconsole-linux-amd64 --repo {REPO}",
      "```", "",
      "`manifest.json` is signed with Ed25519 (`manifest.json.sig`). The panel ships the public key inside the binary and only trusts a manifest with a valid signature."]
with open(os.path.join(out, "NOTES.md"), "w", encoding="utf-8") as f:
    f.write("\n".join(n) + "\n")

print(json.dumps(checks, ensure_ascii=False, indent=2))
failed = [c["name"] for c in checks if c["status"] == "fail"]
if failed:
    sys.exit("Not published, failed checks: " + ", ".join(failed))
