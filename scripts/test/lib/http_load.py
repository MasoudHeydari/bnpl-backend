"""Shared HTTP load helpers for scripts/test/*-load harnesses."""

from __future__ import annotations

import json
import os
import statistics
import time
from concurrent.futures import ThreadPoolExecutor, as_completed
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Callable


def env_int(name: str, default: int) -> int:
    raw = os.environ.get(name, "").strip()
    if not raw:
        return default

    return int(raw)


def env_float(name: str, default: float) -> float:
    raw = os.environ.get(name, "").strip()
    if not raw:
        return default

    return float(raw)


def env_truthy(name: str) -> bool:
    return os.environ.get(name, "").strip().lower() in {"1", "true", "yes", "on"}


def percentile_ms(latencies_s: list[float], p: float) -> float:
    if not latencies_s:
        return 0.0

    ms = sorted(x * 1000.0 for x in latencies_s)
    if len(ms) == 1:
        return ms[0]

    if p <= 0:
        return ms[0]

    if p >= 100:
        return ms[-1]

    # Nearest-rank for small samples; statistics.quantiles for n>=2 when p in 1..99.
    if len(ms) >= 100 and 1 <= p <= 99:
        return statistics.quantiles(ms, n=100)[int(p) - 1]

    rank = max(0, min(len(ms) - 1, int(round((p / 100.0) * (len(ms) - 1)))))
    return ms[rank]


@dataclass
class RequestResult:
    status: int
    latency_s: float | None
    error: str | None = None


@dataclass
class LoadSummary:
    wall_s: float
    completed: int
    transport_errors: int
    statuses: dict[int, int]
    latencies_s: list[float]
    target_rpm: float | None = None

    @property
    def approx_rpm(self) -> float:
        if self.wall_s <= 0:
            return 0.0

        return (self.completed / self.wall_s) * 60.0

    def as_dict(self) -> dict[str, Any]:
        return {
            "wall_seconds": round(self.wall_s, 4),
            "completed": self.completed,
            "transport_errors": self.transport_errors,
            "approx_rpm": round(self.approx_rpm, 2),
            "target_rpm": self.target_rpm,
            "latency_ms": {
                "p50": round(percentile_ms(self.latencies_s, 50), 3),
                "p95": round(percentile_ms(self.latencies_s, 95), 3),
                "p99": round(percentile_ms(self.latencies_s, 99), 3),
                "max": round(max(self.latencies_s) * 1000.0, 3) if self.latencies_s else 0.0,
            },
            "statuses": dict(sorted(self.statuses.items())),
            "error_rate": (
                round(self.transport_errors / max(1, self.completed + self.transport_errors), 6)
            ),
        }


def run_fixed_total(
    do_one: Callable[[], RequestResult],
    *,
    total: int,
    concurrency: int,
) -> LoadSummary:
    latencies: list[float] = []
    statuses: dict[int, int] = {}
    errors = 0
    completed = 0

    wall_start = time.perf_counter()
    with ThreadPoolExecutor(max_workers=max(1, concurrency)) as pool:
        futures = [pool.submit(do_one) for _ in range(total)]
        for fut in as_completed(futures):
            result = fut.result()
            if result.error is not None or result.latency_s is None:
                errors += 1
                continue

            latencies.append(result.latency_s)
            completed += 1
            statuses[result.status] = statuses.get(result.status, 0) + 1

    return LoadSummary(
        wall_s=time.perf_counter() - wall_start,
        completed=completed,
        transport_errors=errors,
        statuses=statuses,
        latencies_s=latencies,
    )


def run_paced_rpm(
    do_one: Callable[[], RequestResult],
    *,
    target_rpm: float,
    duration_s: float,
    concurrency: int,
) -> LoadSummary:
    """Open-loop paced arrivals at target_rpm for duration_s (best-effort)."""
    if target_rpm <= 0 or duration_s <= 0:
        raise ValueError("target_rpm and duration_s must be positive")

    interval = 60.0 / target_rpm
    planned = max(1, int(duration_s / interval))
    latencies: list[float] = []
    statuses: dict[int, int] = {}
    errors = 0
    completed = 0

    wall_start = time.perf_counter()
    with ThreadPoolExecutor(max_workers=max(1, concurrency)) as pool:
        futures = []
        for i in range(planned):
            scheduled = wall_start + (i * interval)
            delay = scheduled - time.perf_counter()
            if delay > 0:
                time.sleep(delay)

            futures.append(pool.submit(do_one))

        for fut in as_completed(futures):
            result = fut.result()
            if result.error is not None or result.latency_s is None:
                errors += 1
                continue

            latencies.append(result.latency_s)
            completed += 1
            statuses[result.status] = statuses.get(result.status, 0) + 1

    return LoadSummary(
        wall_s=time.perf_counter() - wall_start,
        completed=completed,
        transport_errors=errors,
        statuses=statuses,
        latencies_s=latencies,
        target_rpm=target_rpm,
    )


def write_json_result(path: Path, payload: dict[str, Any]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(payload, indent=2, sort_keys=True) + "\n", encoding="utf-8")
