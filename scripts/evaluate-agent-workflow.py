#!/usr/bin/env python3
"""Compare two local solidlint builds without fetching modules.

Run with the same Go toolchain on PATH for both binaries, for example
  python3 scripts/evaluate-agent-workflow.py old new samples/cmp samples/chi \
      testdata/violations testdata/clean > results.json

Use trusted local Go modules or standalone fixture directories without symlinks.
Each private copy is primed with stable typed checks. Timings are wall-clock
milliseconds for default CLI checks (including startup), with independent empty
solidlint caches per pair member, immediate reuse, then reuse after a blank line
is prepended to one source file. Go's build cache and OS caches remain shared.
Alternate which build runs first. Report medians and raw observations. Output
sizes count bytes, including newlines, and exclude stderr. No source or full
diagnostic text is retained. A canonical mismatch produces exit status 1.
Use --stages for a separate diagnostic run with solidlint -timings enabled.
LoadAndTypes is measured by the tool. It excludes process startup and can
overlap other work, so don't sum stage durations to estimate wall time.
"""
import argparse
import hashlib
import json
import math
import os
from pathlib import Path
import shutil
import statistics
import subprocess
import sys
import tempfile
import time


def invoke(binary, root, *args, loads=None):
    if loads is not None:
        args = ("-timings", *args)
    start = time.perf_counter_ns()
    run = subprocess.run([binary, *args], cwd=root, capture_output=True, check=False)
    elapsed = (time.perf_counter_ns() - start) / 1e6
    if loads is not None and run.stderr.startswith(b"solidlint: timings_ns="):
        timings = json.loads(run.stderr.split(b"=", 1)[1])
        loads.append(round(timings["LoadAndTypes"] / 1e6, 3))
    elif loads is not None or run.stderr:
        raise RuntimeError(f"{binary} {args} exit {run.returncode}: {run.stderr.decode()}")
    if run.returncode not in (0, 1):
        raise RuntimeError(f"{binary} {args} exit {run.returncode}: {run.stderr.decode()}")
    return run.stdout, run.returncode, round(elapsed, 3)


def review(binary, root, encoding):
    flags = ["-analysis=types", "-profile=stable", "-cache=false"]
    raw, status, _ = invoke(binary, root, "check", *flags, "-format=json", "./...")
    findings = json.loads(raw)
    report = "../review.json"
    preview, agent_status, _ = invoke(binary, root, "check", *flags, "-format=agent",
                                      "-limit=5", f"-agent-out={report}", "./...")
    artifact = root / report
    sizes = dict(json_bytes=len(raw), exit=status, agent_exit=agent_status,
                 preview_bytes=len(preview), report_bytes=artifact.stat().st_size)
    explanation = b""
    if findings:
        prefix = preview.split(b"omitted=", 1)[1].splitlines()[1].split()[0].decode()
        explanation, code, ms = invoke(binary, root, "explain", prefix,
                                       f"-from-report={report}")
        if code or not explanation:
            raise RuntimeError("offline explanation failed")
        sizes.update(explain_bytes=len(explanation), explain_ms=ms)
    if encoding:
        def count(data):
            return len(encoding.encode_ordinary(data.decode("utf-8")))
        sizes.update(json_tokens=count(raw), preview_tokens=count(preview),
                     explain_tokens=count(explanation),
                     investigation_tokens=count(preview) + count(explanation))
    artifact.unlink()
    return raw, sizes, findings


def benchmark(root, builds, source, repeats, stages):
    before = source.read_bytes()
    source.chmod(source.stat().st_mode | 0o200)
    phases = ("cold", "warm", "shift")
    runs = {phase: {key: [] for key in builds} for phase in phases}
    loads = {phase: {key: [] for key in builds} for phase in phases}
    reference = {}
    equal = True
    for i in range(repeats):
        order = list(builds) if i % 2 == 0 else list(reversed(builds))
        for key in order:
            cache = f"-cache-dir=../cache-{i}-{key}"
            for phase in phases:
                if phase == "shift":
                    source.write_bytes(b"\n" + before)
                data, code, ms = invoke(builds[key], root, cache, "./...",
                                        loads=loads[phase][key] if stages else None)
                runs[phase][key].append(ms)
                expected = reference.setdefault(phase == "shift", (data, code))
                equal &= expected == (data, code)
            source.write_bytes(before)
    for phase, result in runs.items():
        old, new = (statistics.median(result[key]) for key in builds)
        # Preserve the measured delta for qualification. Rounding to display
        # precision here can turn a small regression above 5% into a pass.
        result.update(old_median=old, new_median=new, delta_pct=100 * (new - old) / old)
        if stages:
            result["load_and_types"] = loads[phase]
    return runs, equal


def evaluate(path, builds, repeats, stages, encoding):
    with tempfile.TemporaryDirectory() as work:
        root = Path(work) / "module"
        if any(p.is_symlink() for p in path.rglob("*")):
            raise ValueError(f"symlink in {path}")
        shutil.copytree(path, root, ignore=shutil.ignore_patterns(".git"))
        if not (root / "go.mod").exists():
            root.chmod(root.stat().st_mode | 0o700)
            (root / "go.mod").write_text("module fixture.local/sample\n\ngo 1.26.0\n")
        old, new = (review(binary, root, encoding) for binary in builds.values())
        findings = new[2]
        source = (root / findings[0]["file"] if findings else
                  min(p for p in root.rglob("*.go") if not p.name.endswith("_test.go")))
        relative = source.resolve().relative_to(root.resolve())
        times, match = benchmark(root, builds, source, repeats, stages)
        return dict(old=old[1], new=new[1], json_equal=old[0] == new[0],
                    exits_equal=old[1]["exit"] == new[1]["exit"] ==
                    old[1]["agent_exit"] == new[1]["agent_exit"],
                    findings=[[item["id"], item["file"]] for item in findings],
                    shifted_file=str(relative), default_equal=match, timings_ms=times)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("old", type=Path)
    parser.add_argument("new", type=Path)
    parser.add_argument("samples", type=Path, nargs="+")
    parser.add_argument("--repeats", type=int, default=3)
    parser.add_argument("--stages", action="store_true", help="collect Go package loading durations")
    parser.add_argument("--tokens", action="store_true", help="count o200k_base tokens with optional tiktoken")
    parser.add_argument("--max-preview-tokens", type=int,
                        help="fail if a candidate preview exceeds this o200k_base token budget")
    parser.add_argument("--max-load", type=float, help="reject a run exceeding this one-minute host load")
    parser.add_argument("--max-slowdown", type=float, help="flag any median default-path slowdown above this percentage")
    args = parser.parse_args()
    if args.repeats < 3 or len(set(p.name for p in args.samples)) != len(args.samples):
        parser.error("use at least three repeats and distinct sample names")
    for value in (args.max_load, args.max_slowdown):
        if value is not None and (not math.isfinite(value) or value < 0):
            parser.error("load and slowdown limits must be finite and nonnegative")
    if args.max_preview_tokens is not None and args.max_preview_tokens <= 0:
        parser.error("preview token budget must be positive")
    encoding = None
    if args.tokens or args.max_preview_tokens:
        try:
            import tiktoken
        except ImportError:
            parser.error("token measurements need the optional tiktoken package")
        encoding = tiktoken.get_encoding("o200k_base")
    os.environ.update(GOPROXY="off", GOWORK="off", GOTOOLCHAIN="local", GOFLAGS="")
    builds = {"old": args.old.resolve(), "new": args.new.resolve()}
    results, loads, regressions = {}, [], []

    def sample_load(after=None):
        try:
            load = os.getloadavg()[0]
        except (AttributeError, OSError):
            load = None
        if load is not None and math.isfinite(load):
            loads.append(load)
        else:
            load = None
        if args.max_load is not None and (load is None or load > args.max_load):
            reason = "unavailable" if load is None else f"{load} exceeds {args.max_load}"
            message = f"One-minute load {reason}. Repeat on an idle host."
            if after is None:
                raise SystemExit(message)
            # Keep completed measurements for diagnosis while failing the run.
            print(message, file=sys.stderr)
            regressions.append([after, "load_1m", load])
            return False
        return True

    sample_load()
    for path in args.samples:
        result = evaluate(path, builds, args.repeats, args.stages, encoding)
        results[path.name] = result
        if args.max_preview_tokens is not None and result["new"]["preview_tokens"] > args.max_preview_tokens:
            regressions.append([path.name, "preview_tokens", result["new"]["preview_tokens"]])
        for phase, metrics in result["timings_ms"].items():
            if args.max_slowdown is not None and metrics["delta_pct"] > args.max_slowdown:
                regressions.append([path.name, phase, metrics["delta_pct"]])
        if not sample_load(path.name):
            break
    output = dict(go=subprocess.check_output(["go", "version"], text=True).strip(),
                  sha256={k: hashlib.sha256(v.read_bytes()).hexdigest() for k, v in builds.items()},
                  samples=results, load_1m=loads, cpus=os.cpu_count(),
                  limits=dict(load=args.max_load, slowdown_pct=args.max_slowdown,
                              preview_tokens=args.max_preview_tokens),
                  gomaxprocs=os.environ.get("GOMAXPROCS"), repeats=args.repeats,
                  tokenizer=encoding.name if encoding else None, regressions=regressions)
    print(json.dumps(output, indent=2))
    parity = all(r["json_equal"] and r["exits_equal"] and r["default_equal"]
                 for r in results.values())
    return int(bool(regressions) or not parity)


if __name__ == "__main__":
    raise SystemExit(main())
