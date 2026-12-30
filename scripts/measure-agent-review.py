#!/usr/bin/env python3
"""Measure local MCP replies. See docs/evaluations/agent-v1.4.md for the protocol."""
import argparse
import hashlib
import json
import math
import os
from pathlib import Path
import platform
import statistics
import subprocess
import sys
import tempfile
import time

import tiktoken

PIN = "aa12ee2791b98a40a3eb67f86117e613763aa6d2"
CONTEXT = "get_architecture_context"
PACKAGE = {"kind": "package", "name": "internal/cli"}
SYMBOL = {"kind": "symbol", "name": "github.com/ExtroNovosib/solidify/internal/cli.Run"}


class Server:
    def __init__(self, binary, root):
        self.process = subprocess.Popen(
            [binary, "mcp", "-root", root], cwd=root,
            stdin=subprocess.PIPE, stdout=subprocess.PIPE,
        )
        self.encoder = tiktoken.get_encoding("o200k_base")
        self.seq = 0

    def __enter__(self):
        self.info = self.request("initialize", {
            "protocolVersion": "2025-11-25", "capabilities": {},
            "clientInfo": {"name": "measure", "version": "1"},
        })[0]["serverInfo"]
        self.process.stdin.write(b'{"jsonrpc":"2.0","method":"notifications/initialized"}\n')
        self.tools = {t["name"] for t in self.request("tools/list", {})[0]["tools"]}
        return self

    def __exit__(self, *_):
        self.process.stdin.close()
        _, status, usage = os.wait4(self.process.pid, 0)
        self.process.returncode = os.waitstatus_to_exitcode(status)
        self.process.stdout.close()
        self.peak_mib = usage.ru_maxrss / (1024**2 if sys.platform == "darwin" else 1024)
        if self.process.returncode:
            raise RuntimeError(f"MCP server exited with {self.process.returncode}")

    def request(self, method, params):
        self.seq += 1
        data = json.dumps(dict(jsonrpc="2.0", id=self.seq, method=method, params=params))
        line = (data + "\n").encode()
        start = time.perf_counter_ns()
        self.process.stdin.write(line)
        self.process.stdin.flush()
        reply = self.process.stdout.readline()
        ms = (time.perf_counter_ns() - start) / 1e6
        obj = json.loads(reply)
        if obj["id"] != self.seq or "error" in obj or len(reply) > 1024**2:
            raise ValueError(str(obj)[:300])
        return obj["result"], ms, len(reply)

    def call(self, label, name, args, allow_size_error=False):
        if name not in self.tools:
            raise ValueError(name)
        result, ms, wire = self.request("tools/call", {"name": name, "arguments": args})
        text = result["content"][0]["text"]
        error = result.get("isError", False)
        if error and not (allow_size_error and "exceeds 1 MiB" in text):
            raise ValueError(text[:300])
        page = {} if error else json.loads(text)
        metric = dict(label=label, ms=ms, wire=wire, bytes=len(text.encode()),
                      tokens=len(self.encoder.encode_ordinary(text)), error=text if error else None)
        for key in ("total", "returned", "omitted", "coverage", "verdict"):
            if key in page:
                metric[key] = page[key]
        return page, metric


def architecture(binary, root, legacy):
    samples = []
    with Server(binary, root) as server:
        if legacy and len(server.tools) != 7:
            raise ValueError("unexpected legacy tool inventory")
        for label, args in [("root", {}), ("package", PACKAGE), ("symbol", SYMBOL)]:
            _, row = server.call(label, CONTEXT, args, allow_size_error=legacy and label != "symbol")
            samples.append(row)
        if not legacy:
            args = dict(PACKAGE, view="summary", sections=["symbols"])
            seen = set()
            while True:
                page, row = server.call("symbols", CONTEXT, args)
                samples.append(row)
                records = page["records"]
                if page["total"] != 291 or len(records) != page["returned"] or not records:
                    raise ValueError(row)
                for record in records:
                    if record["section"] != "symbols" or record["ref"] in seen:
                        raise ValueError(record)
                    seen.add(record["ref"])
                if not page.get("cursor"):
                    break
                args["cursor"] = page["cursor"]
            if len(seen) != 291:
                raise ValueError(len(seen))
    return dict(info=server.info, tools=len(server.tools), peak_mib=server.peak_mib, samples=samples)


def fixture(root):
    (root / "go.mod").write_text("module bench.example/review\n\ngo 1.26.0\n")
    (root / ".solidify.yml").write_text("{}\n")
    (root / "contracts").mkdir()
    contract = root / "contracts/reader.go"
    contract.write_text("package contracts\n\ntype Reader interface { Read() int }\n")
    for n in range(24):
        name = f"client{n:02}"
        (root / name).mkdir()
        (root / name / "use.go").write_text(
            f'package {name}\n\nimport "bench.example/review/contracts"\n\n'
            'func Use(r contracts.Reader) int { return r.Read() }\n')
    return {"leaf": root / "client00/use.go", "interface": contract}


def trial(binary, root, kind, n):
    root.mkdir()
    target = fixture(root)[kind]
    before = target.read_text()
    samples = []
    with Server(binary, root) as server:
        for i in range(n + 1):
            page, row = server.call("warm" if i else "cold", "get_edit_context",
                                    {"symbol": "Reader", "view": "summary"})
            if page["coverage"]["packages"] != 25 or page["coverage"]["incomplete"]:
                raise ValueError(row)
            samples.append(row)
        start, row = server.call("begin", "begin_review", {"view": "summary"})
        samples.append(row)
        for i in range(n):
            marker = f"Added{i:03}"
            if kind == "leaf":
                updated = before + f"func {marker}() int {{ return {i} }}\n"
            else:
                updated = before.replace("Read() int", f"Read() int; {marker}() int")
            target.write_text(updated)
            page, row = server.call(kind, "review_changes",
                                    {"sessionId": start["sessionId"], "view": "summary"})
            if page["coverage"]["incomplete"] or page["coverage"]["packages"] != 25:
                raise ValueError(row)
            row["marker_visible"] = marker in json.dumps(page["records"])
            samples.append(row)
    return dict(kind=kind, peak_mib=server.peak_mib, samples=samples)


def aggregate(trials):
    groups = {}
    for trial_data in trials:
        for row in trial_data["samples"]:
            groups.setdefault(row["label"], []).append(row)
    result = {}
    for label, rows in groups.items():
        stats = {"n": len(rows)}
        for key in ("ms", "bytes", "tokens", "wire"):
            values = sorted(r[key] for r in rows)
            stats[key] = {"median": statistics.median(values), "p95": values[math.ceil(.95 * len(values)) - 1]}
        if "marker_visible" in rows[0]:
            stats["marker_visible"] = sum(row["marker_visible"] for row in rows)
        result[label] = stats
    return result


def tables(result):
    print(f"Candidate SHA-256 `{result['sha256']}`.")
    print("\n| Build | Request | Result | ms | Text bytes | Tokens | Wire bytes |")
    print("|---|---|---|---:|---:|---:|---:|")
    for build in ("legacy", "candidate"):
        for row in result[build]["samples"][:3]:
            outcome = "size error" if row["error"] else "full"
            if "total" in row:
                outcome = f"{row['returned']} of {row['total']}"
            print(f"| {build} | {row['label']} | {outcome} | {row['ms']:.1f} | "
                  f"{row['bytes']} | {row['tokens']} | {row['wire']} |")
    pages = result["candidate"]["samples"][3:]
    print(f"| candidate | all symbol pages | 291 of 291 | {sum(p['ms'] for p in pages):.1f} | "
          f"{sum(p['bytes'] for p in pages)} | {sum(p['tokens'] for p in pages)} | "
          f"{sum(p['wire'] for p in pages)} |")
    print(f"\nThe {len(pages)} symbol pages peaked at {max(p['wire'] for p in pages)} wire bytes per reply. "
          f"Peak RSS was {result['legacy']['peak_mib']:.1f} MiB for legacy and "
          f"{result['candidate']['peak_mib']:.1f} MiB for the candidate.")
    print("\n| Fixture call | n | ms | Text bytes | Tokens | Wire bytes | Edit visible |")
    print("|---|---:|---:|---:|---:|---:|---:|")
    for label, stats in result["summary"].items():
        cells = [f"{stats[k]['median']:g} / {stats[k]['p95']:g}" for k in ("bytes", "tokens", "wire")]
        print(f"| {label} | {stats['n']} | {stats['ms']['median']:.1f} / {stats['ms']['p95']:.1f} | "
              + " | ".join(cells) + f" | {stats.get('marker_visible', '—')} |")
    print(f"\nPeak RSS across fixture runs was {max(t['peak_mib'] for t in result['trials']):.1f} MiB.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("input", type=Path, help="candidate binary, or results JSON with --tables")
    parser.add_argument("--tables", action="store_true", help="render saved results as Markdown")
    parser.add_argument("--rounds", type=int, default=10)
    parser.add_argument("--edits", type=int, default=2)
    args = parser.parse_args()
    if args.rounds < 1 or args.edits < 1:
        parser.error("rounds and edits must be positive")
    if args.tables:
        tables(json.loads(args.input.read_text()))
        return
    binary = args.input.resolve(strict=True)
    os.environ.update(GOWORK="off", GOPROXY="off", GOTOOLCHAIN="local")
    result = dict(pin=PIN, sha256=hashlib.sha256(binary.read_bytes()).hexdigest(),
                  platform=platform.platform(), go=subprocess.check_output(["go", "version"], text=True).strip(),
                  rounds=args.rounds, edits=args.edits, trials=[])
    with tempfile.TemporaryDirectory() as tmp:
        base = Path(tmp).resolve()
        source = base / "source"
        source.mkdir()
        archive = base / "source.tar"
        subprocess.run(["git", "archive", "-o", archive, PIN], check=True)
        subprocess.run(["tar", "-xf", archive, "-C", source], check=True)
        legacy = base / "old"
        subprocess.run(["go", "build", "-buildvcs=false", "-o", legacy, "./cmd/solidlint"], cwd=source, check=True)
        result["legacy"] = architecture(legacy, source, True)
        result["candidate"] = architecture(binary, source, False)
        for i in range(args.rounds):
            for kind in (["leaf", "interface"] if i % 2 == 0 else ["interface", "leaf"]):
                result["trials"].append(trial(binary, base / f"{kind}{i}", kind, args.edits))
    result["summary"] = aggregate(result["trials"])
    print(json.dumps(result, indent=2))


if __name__ == "__main__":
    main()
