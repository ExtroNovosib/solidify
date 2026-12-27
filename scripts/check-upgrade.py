#!/usr/bin/env python3
"""Exercise the v0.8.0 -> candidate contract in a disposable Go consumer."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile


def require(ok, message):
    if not ok:
        raise SystemExit(message)


def replay(old, new, root):
    def run(binary, *args, status=0):
        proc = subprocess.run([binary, *args], cwd=root, capture_output=True, timeout=90)
        require(proc.returncode == status,
                f"{binary} {args} exited {proc.returncode}, expected {status}\n"
                f"{proc.stderr.decode(errors='replace')}\n{proc.stdout[:512]!r}")
        return proc.stdout

    def scan(binary, *args, status=1):
        return json.loads(run(binary, "check", "-format=json", *args, "./...", status=status))

    def stable(binary):
        checks = json.loads(run(binary, "checks", "list", "-format=json"))
        return {row["id"] for row in checks if row["maturity"] == "stable"}

    require(run(old, "-version").strip() == b"v0.8.0", "expected a v0.8.0 reference build")
    reference = stable(old)
    promoted = {"SOLID-D/layer-import", "SOLID-D/interface-contract"}
    require(len(reference) == 7 and stable(new) == reference | promoted,
            "unexpected stable check selection since v0.8.0")

    (root / "go.mod").write_text("module example.com/upgrade\n\ngo 1.26.0\n")
    source = "package upgrade\n\ntype Wide interface { A(); B(); C(); D(); E(); F(); G(); H(); I() }\n"
    (root / "wide.go").write_text(source)
    (root / ".solidify.yml").write_bytes(run(old, "config", "init"))
    run(new, "config", "validate", ".solidify.yml")
    run(new, "check", "-analysis=invalid", "./...", status=2)
    expected = scan(old)
    require(len(expected) == 1, "expected exactly one reference finding")
    issue = expected[0]
    require((issue["schemaVersion"], issue["fingerprintVersion"], issue["id"],
             issue["severity"], issue["file"], issue["line"], issue["column"]) ==
            (3, 4, "SOLID-I/fat-interface", "warning", "wide.go", 3, 6),
            f"unexpected reference finding {issue}")
    fingerprint = issue["fingerprint"]
    for mode in ("syntax", "types", "auto"):
        flag = "-analysis=" + mode
        for cache in ("-cache=false", "-cache-dir=cache", "-cache-dir=cache"):
            require(scan(old, flag, cache) == scan(new, flag, cache) == expected,
                    f"JSON mismatch for {mode} with {cache}")
    require(json.loads(run(new, "-format=json", "-fail=false", "./...")) == expected,
            "implicit check or report-only mode changed")
    for binary in (old, new):
        sarif = json.loads(run(binary, "check", "-format=sarif", "./...", status=1))
        result, = sarif["runs"][0]["results"]
        location = result["locations"][0]["physicalLocation"]
        require(sarif["version"] == "2.1.0" and result["ruleId"] == issue["id"]
                and result["level"] == "warning"
                and result["partialFingerprints"]["solidlint/v4"] == fingerprint
                and location["artifactLocation"]["uri"] == issue["file"]
                and location["region"]["startLine"] == issue["line"],
                f"SARIF identity drift in {binary}")

    run(old, "check", "-format=agent", "-agent-out=review.json", "./...", status=1)
    args = ("explain", fingerprint[:8], "-from-report=review.json", "-format=json")
    explanation = json.loads(run(old, *args))
    require(explanation and json.loads(run(new, *args)) == explanation,
            "offline explanation changed for a saved v0.8.0 review")
    for binary, verdict, status in ((old, "REVIEW_REQUIRED", 1), (new, "PASS", 0)):
        run(binary, "snapshot", "-out=before.json", "./...")
        report = json.loads(run(new, "verify", "-before=before.json", "-format=json",
                                "./...", status=status))
        require(report["verdict"] == verdict and report["unchanged"] == 1
                and not report["changes"] and report["behavior"] == "untested",
                f"unexpected snapshot verdict from {binary}")

    baseline = "-baseline=debt.json"
    run(old, "baseline", "init", baseline, "-baseline-owner=compat",
        "-baseline-reason=Reviewed upgrade fixture", "./...")
    saved = (root / "debt.json").read_bytes()
    require(json.loads(saved)["version"] == 5 and scan(new, baseline, status=0) == [],
            "candidate did not accept the reference baseline")
    (root / "another.go").write_text(source.replace("Wide", "Another"))
    fresh, = scan(new, baseline)
    require(fresh["id"] == issue["id"] and fresh["file"] == "another.go"
            and fresh["fingerprint"] != fingerprint and (root / "debt.json").read_bytes() == saved,
            "baseline hid new debt or was modified")
    print("v0.8.0 upgrade passed for stable checks, config, exits, all analysis modes, "
          "cache reuse, JSON, SARIF, saved reviews, snapshots and baselines")


if __name__ == "__main__":
    require(len(sys.argv) == 3, "usage: check-upgrade.py REFERENCE CANDIDATE")
    os.environ.update(GOWORK="off", GOPROXY="off", GOFLAGS="", GOTOOLCHAIN="local")
    with tempfile.TemporaryDirectory() as work:
        replay(Path(sys.argv[1]).resolve(), Path(sys.argv[2]).resolve(), Path(work))
