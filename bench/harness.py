#!/usr/bin/env python3
"""Runs every benchmark runner, measures cold start and artifact size, and
writes results/<date>-<machine>.json. Standard library only.

Called by run.sh after it has built/installed each runner. Run directly with:
    python3 -I harness.py [--iters N] [--warmup N] [--reps N] [--cold N] [--only a,b]
"""

from __future__ import annotations

import argparse
import datetime as dt
import json
import os
import platform
import re
import statistics
import subprocess
import sys
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent

# Each runner: how to invoke it, what to size, and how to report its runtime.
RUNNERS = {
    "goflow": {
        "cmd": [str(HERE / "goflow/bin/goflow-bench")],
        "artifact": {"kind": "go_binary", "path": HERE / "goflow/bin/goflow-bench", "stripped": HERE / "goflow/bin/goflow-bench-stripped"},
    },
    "eino": {
        "cmd": [str(HERE / "eino/bin/eino-bench")],
        "artifact": {"kind": "go_binary", "path": HERE / "eino/bin/eino-bench", "stripped": HERE / "eino/bin/eino-bench-stripped"},
    },
    "langchaingo": {
        "cmd": [str(HERE / "langchaingo/bin/langchaingo-bench")],
        "artifact": {"kind": "go_binary", "path": HERE / "langchaingo/bin/langchaingo-bench", "stripped": HERE / "langchaingo/bin/langchaingo-bench-stripped"},
    },
    "vercel-ai": {
        "cmd": ["node", str(HERE / "vercel-ai/bench.mjs")],
        "artifact": {"kind": "install_footprint", "path": HERE / "vercel-ai/node_modules"},
    },
    "langgraph": {
        "cmd": [str(HERE / "langgraph/.venv/bin/python"), "-I", str(HERE / "langgraph/bench.py")],
        "artifact": {"kind": "install_footprint", "path": HERE / "langgraph/.venv/lib"},
    },
}

NOT_RUN = {
    "langflow": "A visual-builder server; flows run over HTTP, so an in-process mocked-model loop would not measure the same thing.",
    "temporal": "Needs a server and has no in-process agent loop; its overhead is dominated by server round-trips.",
    "inngest": "Functions run through the Inngest server over HTTP; there is no in-process equivalent of these tasks.",
    "genkit": "No runner written yet.",
    "mastra": "No runner written yet.",
    "langchain-js": "No runner written yet; LangChain/LangGraph is measured in Python.",
}

TASKS = {
    "agent_loop": "One prompt; the mocked model asks for one tool call per turn for 10 turns, then answers (11 model calls, 10 tool executions). Time per complete run.",
    "fanout_0ms": "One model turn returns 100 tool calls; the framework executes them and joins the results, then the model answers. Tools return immediately. Time per complete run.",
    "fanout_10ms": "Same as fanout_0ms, but each tool waits 10 ms (simulated I/O). Ideal concurrent execution is about 10 ms; fully sequential execution is about 1,000 ms.",
    "workflow": "A 10-step sequential pipeline (each step increments a counter) using the framework's workflow/graph primitive, in memory with no persistence. Time per complete run.",
    "queue": "Enqueue 10,000 no-op jobs on an in-memory queue and drain them with GOMAXPROCS workers (GoFlow only; the others have no in-process queue).",
    "coldstart": "Fresh process start until the runner prints the result of one agent_loop run (includes runtime start-up, module loading and one run). Median of N spawns after one discarded spawn.",
    "memory": "rss_after_warmup_kb: resident set size (ps) right after the agent_loop task. peak_rss_kb: maximum RSS (getrusage) over the whole measured run.",
    "artifact": "Go: size of the compiled benchmark binary (default build and with -ldflags='-s -w'). Node/Python: total apparent size of installed dependencies (node_modules / venv lib), which is not a deployable bundle size.",
}


def sh(cmd: list[str]) -> str:
    try:
        return subprocess.check_output(cmd, text=True, stderr=subprocess.STDOUT).strip()
    except Exception as e:  # noqa: BLE001
        return f"unavailable ({e.__class__.__name__})"


def machine() -> dict:
    info = {"os": f"{platform.system()} {platform.release()}", "arch": platform.machine()}
    if sys.platform == "darwin":
        info["cpu"] = sh(["sysctl", "-n", "machdep.cpu.brand_string"])
        info["cpu_cores"] = int(sh(["sysctl", "-n", "hw.ncpu"]))
        info["cpu_perf_cores"] = int(sh(["sysctl", "-n", "hw.perflevel0.physicalcpu"]) or 0)
        info["ram_gb"] = round(int(sh(["sysctl", "-n", "hw.memsize"])) / 2**30, 1)
        info["os"] = f"macOS {sh(['sw_vers', '-productVersion'])} ({sh(['sw_vers', '-buildVersion'])})"
        info["model"] = sh(["sysctl", "-n", "hw.model"])
    else:
        info["cpu"] = platform.processor() or "unknown"
        info["cpu_cores"] = os.cpu_count()
        try:
            mem = Path("/proc/meminfo").read_text().split("\n")[0]
            info["ram_gb"] = round(int(re.findall(r"\d+", mem)[0]) / 2**20, 1)
        except OSError:
            pass
    info["bench_volume"] = bench_volume()
    info["power"] = sh(["pmset", "-g", "batt"]).split("\n")[0] if sys.platform == "darwin" else "unknown"
    return info


def bench_volume() -> str:
    """Filesystem holding the runners (cold start of Node/Python reads many small files)."""
    best = ("", "unknown")
    for line in sh(["mount"]).splitlines():
        m = re.match(r"^(.*?) on (.*?) \((.*?)[,)]", line)
        if m and str(HERE).startswith(m.group(2)) and len(m.group(2)) > len(best[0]):
            best = (m.group(2), m.group(3))
    where = "external volume" if best[0].startswith("/Volumes/") else "system volume"
    return f"{best[1]} ({where})"


def runtimes() -> dict:
    return {
        "go": sh(["go", "version"]),
        "node": sh(["node", "--version"]),
        "python (langgraph venv)": sh([str(HERE / "langgraph/.venv/bin/python"), "--version"]),
    }


def apparent_size(path: Path) -> int:
    if path.is_file():
        return path.stat().st_size
    total = 0
    for dirpath, _, files in os.walk(path):
        for f in files:
            p = os.path.join(dirpath, f)
            if not os.path.islink(p):
                total += os.path.getsize(p)
    return total


def artifact(spec: dict) -> dict:
    out = {"kind": spec["kind"]}
    if not spec["path"].exists():
        return {**out, "skipped": f"{spec['path']} not found"}
    out["bytes"] = apparent_size(spec["path"])
    if spec.get("stripped") and spec["stripped"].exists():
        out["stripped_bytes"] = apparent_size(spec["stripped"])
    return out


def run_json(cmd: list[str]) -> dict:
    p = subprocess.run(cmd, capture_output=True, text=True)
    if p.returncode != 0:
        raise RuntimeError(f"{' '.join(cmd)} failed ({p.returncode}): {p.stderr.strip()[-2000:]}")
    return json.loads(p.stdout.strip().splitlines()[-1])


def coldstart(cmd: list[str], n: int) -> dict:
    """Time from spawn until the first stdout line (the result) arrives."""
    samples = []
    for i in range(n + 1):
        t0 = time.perf_counter()
        p = subprocess.Popen(cmd + ["--coldstart"], stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        line = p.stdout.readline()
        elapsed = (time.perf_counter() - t0) * 1000
        p.wait()
        try:
            ok = p.returncode == 0 and json.loads(line).get("coldstart") is True
        except json.JSONDecodeError:
            ok = False
        if not ok:
            raise RuntimeError(f"cold start probe failed: {p.stderr.read()[-2000:]}")
        if i > 0:  # first spawn only warms the OS file cache
            samples.append(elapsed)
    samples.sort()
    return {"unit": "ms", "n": len(samples), "median": statistics.median(samples), "min": samples[0], "max": samples[-1], "samples": [round(s, 2) for s in samples]}


def summarize_runs(runs: list[dict]) -> dict:
    """Median across repetitions of each per-run statistic."""
    tasks: dict = {}
    for name, first in runs[0]["tasks"].items():
        if "skipped" in first:
            tasks[name] = first
            continue
        if first.get("unit") == "us":
            tasks[name] = {
                "unit": "us",
                "n_per_rep": first["n"],
                "reps": len(runs),
                **{k: statistics.median(r["tasks"][name][k] for r in runs) for k in ("median", "p95", "mean", "min")},
            }
        else:
            tasks[name] = {**first, "jobs_per_s": statistics.median(r["tasks"][name]["jobs_per_s"] for r in runs), "reps": len(runs)}
    memory = {k: statistics.median(r["memory"][k] for r in runs) for k in runs[0]["memory"]}
    return {"tasks": tasks, "memory": memory}


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--iters", type=int, default=200)
    ap.add_argument("--warmup", type=int, default=50)
    ap.add_argument("--reps", type=int, default=3, help="full repetitions per runner")
    ap.add_argument("--cold", type=int, default=10, help="cold-start spawns per runner")
    ap.add_argument("--only", default="", help="comma-separated runner ids")
    ap.add_argument("--out", default="")
    a = ap.parse_args()

    only = [s for s in a.only.split(",") if s]
    load_start = os.getloadavg()
    results: dict = {}
    for rid, spec in RUNNERS.items():
        if only and rid not in only:
            continue
        print(f"[bench] {rid}: {a.reps} x (iters={a.iters}, warmup={a.warmup})", file=sys.stderr, flush=True)
        try:
            runs = [run_json(spec["cmd"] + ["--iters", str(a.iters), "--warmup", str(a.warmup)]) for _ in range(a.reps)]
            print(f"[bench] {rid}: cold start x{a.cold}", file=sys.stderr, flush=True)
            cold = coldstart(spec["cmd"], a.cold)
            summary = summarize_runs(runs)
            results[rid] = {
                "status": "ok",
                "name": runs[0]["name"],
                "version": runs[0]["version"],
                "runtime": runs[0]["runtime"],
                **summary,
                "coldstart": cold,
                "artifact": artifact(spec["artifact"]),
                "raw_runs": runs,
            }
        except Exception as e:  # noqa: BLE001
            results[rid] = {"status": "not run", "reason": f"runner failed on this machine: {e}"}
            print(f"[bench] {rid}: FAILED {e}", file=sys.stderr)
    for rid, reason in NOT_RUN.items():
        results.setdefault(rid, {"status": "not run", "reason": reason})

    m = machine()
    m["load_avg_1_5_15_at_start"] = [round(x, 2) for x in load_start]
    m["load_avg_1_5_15_at_end"] = [round(x, 2) for x in os.getloadavg()]
    now = dt.datetime.now(dt.timezone.utc)
    git_rev = sh(["git", "-C", str(ROOT), "rev-parse", "--short", "HEAD"])
    dirty = sh(["git", "-C", str(ROOT), "status", "--porcelain", "--", "pkg", "go.mod"]) != ""
    doc = {
        "schema": 1,
        "generated_at": now.isoformat(timespec="seconds"),
        "goflow_commit": git_rev + ("-dirty" if dirty else ""),
        "machine": m,
        "runtimes": runtimes(),
        "methodology": {
            "summary": "Framework overhead only. Every runner uses an in-process mocked model with zero latency (no network, no tokens) that decides its reply from the conversation it is given, so all frameworks run the same conversation. Times are wall-clock per complete task run; lower is better.",
            "iterations": a.iters,
            "warmup": a.warmup,
            "repetitions": a.reps,
            "aggregation": "Each repetition reports median/p95/mean/min over `iterations` timed runs after `warmup` untimed runs; the file reports the median of those values across repetitions. fanout_10ms uses max(5, iterations/20) runs and 1 warm-up.",
            "coldstart_spawns": a.cold,
            "tasks": TASKS,
            "docs": "https://github.com/nuulab/goflow/tree/main/bench",
        },
        "frameworks": results,
    }
    slug = re.sub(r"[^a-z0-9]+", "-", (m.get("cpu") or "machine").lower()).strip("-")
    slug = slug.replace("apple-", "") if slug.startswith("apple-") else slug
    out = Path(a.out) if a.out else HERE / "results" / f"{now:%Y-%m-%d}-{platform.system().lower()}-{slug}.json"
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(doc, indent=2) + "\n")
    print(str(out))


if __name__ == "__main__":
    main()
