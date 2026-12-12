"""Shared HTTP load helpers for scripts/test/*-load harnesses."""

from __future__ import annotations

import json
import os
import ssl
import statistics
import time
import urllib.error
import urllib.request
from concurrent.futures import ThreadPoolExecutor, as_completed
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Callable


def load_dotenv(repo_root: Path | None = None) -> None:
    """Load unset keys from the repo `.env` via setdefault (never overrides)."""
    root = repo_root or Path(__file__).resolve().parents[3]
    env_path = root / ".env"
    if not env_path.is_file():
        return

    for raw in env_path.read_text(encoding="utf-8").splitlines():
        line = raw.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue

        key, _, value = line.partition("=")
        key = key.strip()
        value = value.strip().strip("'").strip('"')
        os.environ.setdefault(key, value)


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
    latency_s: float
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


def http_request(
    method: str,
    url: str,
    *,
    headers: dict[str, str] | None = None,
    body: bytes | None = None,
    ssl_context: ssl.SSLContext | None = None,
    timeout: float = 30.0,
) -> RequestResult:
    started = time.perf_counter()
    req = urllib.request.Request(url, data=body, headers=headers or {}, method=method)
    try:
        with urllib.request.urlopen(req, context=ssl_context, timeout=timeout) as resp:
            _ = resp.read()
            return RequestResult(int(resp.status), time.perf_counter() - started, None)
    except urllib.error.HTTPError as err:
        _ = err.read()
        return RequestResult(int(err.code), time.perf_counter() - started, None)
    except Exception as err:  # noqa: BLE001 - report any transport failure
        return RequestResult(0, time.perf_counter() - started, str(err))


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
            latencies.append(result.latency_s)
            if result.error is not None:
                errors += 1
                continue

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
            latencies.append(result.latency_s)
            if result.error is not None:
                errors += 1
                continue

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
