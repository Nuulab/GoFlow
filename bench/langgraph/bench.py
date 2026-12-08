"""Framework-overhead benchmark for LangChain v1 agents / LangGraph (Python).

Every task uses a fake chat model (no network, zero model latency). Like the
mocks of the other runners in ../, it decides its reply from the conversation
it receives: it counts the ToolMessages it already holds.

Usage: .venv/bin/python bench.py [--iters N] [--warmup N] [--coldstart]
Prints one JSON object on stdout (see ../README.md for the schema).
"""

from __future__ import annotations

import argparse
import json
import os
import platform
import resource
import subprocess
import sys
import time
from importlib.metadata import version
from typing import Any, TypedDict

from langchain.agents import create_agent
from langchain_core.language_models.chat_models import BaseChatModel
from langchain_core.messages import AIMessage, BaseMessage, ToolMessage
from langchain_core.outputs import ChatGeneration, ChatResult
from langchain_core.tools import tool
from langgraph.graph import END, START, StateGraph

AGENT_TOOL_CALLS = 10
FANOUT = 100
SLOW_TOOL_S = 0.010
WORKFLOW_STEPS = 10


class FakeToolModel(BaseChatModel):
    """Deterministic fake chat model that emits tool calls.

    langchain-core's bundled fakes (GenericFakeChatModel etc.) do not implement
    bind_tools(), which create_agent requires, so this subclasses BaseChatModel
    directly. bind_tools() returns self: the reply logic ignores the schema.
    """

    mode: str = "loop"  # "loop" or "fanout"

    @property
    def _llm_type(self) -> str:
        return "fake-tool-model"

    def bind_tools(self, tools: Any, **kwargs: Any) -> "FakeToolModel":
        return self

    def _generate(self, messages: list[BaseMessage], stop: Any = None, run_manager: Any = None, **kwargs: Any) -> ChatResult:
        n = sum(1 for m in messages if isinstance(m, ToolMessage))
        if self.mode == "loop":
            if n >= AGENT_TOOL_CALLS:
                msg = AIMessage(content="done")
            else:
                msg = AIMessage(content="", tool_calls=[{"id": f"call_{n}", "name": "echo", "args": {"i": n}}])
        else:
            if n > 0:
                msg = AIMessage(content="joined")
            else:
                msg = AIMessage(content="", tool_calls=[{"id": f"call_{i}", "name": "echo", "args": {"i": i}} for i in range(FANOUT)])
        return ChatResult(generations=[ChatGeneration(message=msg)])


@tool("echo")
def echo(i: int) -> str:
    """Echo the input index."""
    return f"ok {i}"


@tool("echo")
def slow_echo(i: int) -> str:
    """Echo the input index after a fixed delay."""
    time.sleep(SLOW_TOOL_S)
    return f"ok {i}"


CONFIG = {"recursion_limit": 1000}
loop_agent = create_agent(model=FakeToolModel(mode="loop"), tools=[echo])
fanout_agent = create_agent(model=FakeToolModel(mode="fanout"), tools=[echo])
fanout_slow_agent = create_agent(model=FakeToolModel(mode="fanout"), tools=[slow_echo])


def agent_loop() -> None:
    out = loop_agent.invoke({"messages": [{"role": "user", "content": "run"}]}, CONFIG)
    msgs = out["messages"]
    tools_run = sum(1 for m in msgs if isinstance(m, ToolMessage))
    if msgs[-1].content != "done" or tools_run != AGENT_TOOL_CALLS:
        raise RuntimeError(f"agent_loop: bad result ({tools_run} tool messages)")


def fanout(agent: Any) -> None:
    out = agent.invoke({"messages": [{"role": "user", "content": "run"}]}, CONFIG)
    msgs = out["messages"]
    tools_run = sum(1 for m in msgs if isinstance(m, ToolMessage))
    if msgs[-1].content != "joined" or tools_run != FANOUT:
        raise RuntimeError(f"fanout: bad result ({tools_run} tool messages)")


class PipeState(TypedDict):
    n: int


def _step(state: PipeState) -> dict:
    return {"n": state["n"] + 1}


def build_pipeline() -> Any:
    g = StateGraph(PipeState)
    prev = START
    for i in range(WORKFLOW_STEPS):
        g.add_node(f"step_{i}", _step)
        g.add_edge(prev, f"step_{i}")
        prev = f"step_{i}"
    g.add_edge(prev, END)
    return g.compile()  # no checkpointer: in-memory run, like the other runners


pipeline_graph = build_pipeline()


def pipeline() -> None:
    out = pipeline_graph.invoke({"n": 0}, CONFIG)
    if out["n"] != WORKFLOW_STEPS:
        raise RuntimeError(f"workflow: bad result {out}")


def stats(samples: list[float]) -> dict:
    s = sorted(samples)
    q = lambda p: s[min(len(s) - 1, int(p * len(s)))]  # noqa: E731
    return {"unit": "us", "n": len(s), "median": q(0.5), "p95": q(0.95), "mean": sum(s) / len(s), "min": s[0], "max": s[-1]}


def measure(fn: Any, iters: int, warmup: int) -> dict:
    for _ in range(warmup):
        fn()
    out = []
    for _ in range(iters):
        t0 = time.perf_counter_ns()
        fn()
        out.append((time.perf_counter_ns() - t0) / 1e3)
    return stats(out)


def rss_kb() -> int:
    return int(subprocess.check_output(["ps", "-o", "rss=", "-p", str(os.getpid())]).strip())


def peak_rss_kb() -> int:
    r = resource.getrusage(resource.RUSAGE_SELF).ru_maxrss
    return r // 1024 if sys.platform == "darwin" else r  # bytes on macOS, KiB on Linux


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--iters", type=int, default=200)
    ap.add_argument("--warmup", type=int, default=50)
    ap.add_argument("--coldstart", action="store_true")
    a = ap.parse_args()

    meta = {
        "framework": "langgraph",
        "name": "LangChain v1 agent / LangGraph",
        "version": f"langgraph {version('langgraph')}, langchain {version('langchain')}, langchain-core {version('langchain-core')}",
        "runtime": f"python {platform.python_version()}",
    }
    if a.coldstart:
        agent_loop()
        print(json.dumps({**meta, "coldstart": True}), flush=True)
        return

    tasks: dict[str, Any] = {}
    tasks["agent_loop"] = measure(agent_loop, a.iters, a.warmup)
    rss_after_warmup = rss_kb()
    tasks["fanout_0ms"] = measure(lambda: fanout(fanout_agent), a.iters, a.warmup)
    tasks["fanout_10ms"] = measure(lambda: fanout(fanout_slow_agent), max(5, a.iters // 20), 1)
    tasks["workflow"] = measure(pipeline, a.iters, a.warmup)
    tasks["queue"] = {"skipped": "No in-process job queue in the open-source libraries (background runs are an Agent Server feature)."}
    print(json.dumps({**meta, "tasks": tasks, "memory": {"rss_after_warmup_kb": rss_after_warmup, "peak_rss_kb": peak_rss_kb()}}), flush=True)


if __name__ == "__main__":
    main()
