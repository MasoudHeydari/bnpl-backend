"""Offline regression coverage for Envoy log projection and event framing."""

import contextlib
import importlib.util
import io
import json
from pathlib import Path
import re
import sys
import tempfile
import types
import unittest
from unittest.mock import patch

HERE = Path(__file__).resolve().parent
SPEC = importlib.util.spec_from_file_location("envoy_collect_logs", HERE / "collect-logs.py")
collector = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(collector)

STAMP = "2026-12-16T05:10:30.174Z"
IDENTIFIER = "00000000-0000-4000-8000-000000000001"
TRACE = "1234567890abcdef1234567890abcdef"
KEY = "PRIVATE-API-KEY"
ACCESS = {
    "timestamp": STAMP, "method": "POST", "response_code": "412", "duration_ms": "123",
    "request_id": IDENTIFIER, "correlation_id": KEY, "trace_id": TRACE,
    "upstream_cluster": "bnpl_backend", "upstream_protocol": "HTTP/2", "response_flags": "DC,URX",
    "response_status_text": KEY, "response_code_details": KEY, "upstream_transport_failure_reason": KEY,
    "connection_termination_details": KEY, "authorization": KEY, "method_raw": KEY,
    "downstream_remote_address": "192.0.2.1:12345", "upstream_service_time_ms": 3,
    "path": "/api/v1/merchant/[REDACTED]",
}


def line(mapping=ACCESS):
    return json.dumps(mapping, ensure_ascii=False).encode("utf-8") + b"\n"


def event(data, pid="42", process="envoy"):
    return f"processname:{process} groupname:{process} pid:{pid}\n".encode() + data


def frame(event_name, serial, body):
    return f"eventname:{event_name} poolserial:{serial} len:{len(body)}\n".encode() + body


class ProjectionTests(unittest.TestCase):
    def test_only_allowlisted_access_data(self):
        projected = collector.project_access(line().decode())
        self.assertEqual(projected, {
            "timestamp": STAMP, "method": "POST", "response_code": 412, "duration_ms": 123,
            "request_id": IDENTIFIER, "trace_id": TRACE, "upstream_cluster": "bnpl_backend",
            "upstream_protocol": "HTTP/2", "response_flags": "DC,URX", "upstream_service_time_ms": 3,
            "path": "/api/v1/merchant/[REDACTED]",
        })
        hostile = {**ACCESS, "path": f"/api/v1/merchant/{KEY}?private", "upstream_cluster": KEY,
                   "method": "GET", "duration_ms": True, "request_id": "a" * 32,
                   "response_flags": f"DC,{KEY}"}
        stripped = collector.project_access(line(hostile).decode())
        self.assertEqual(stripped, {"timestamp": STAMP, "method": "GET", "response_code": 412,
                                    "trace_id": TRACE, "upstream_protocol": "HTTP/2", "upstream_service_time_ms": 3})
        self.assertNotIn(KEY, json.dumps(stripped))

    def test_known_paths_match_canonical_lua_literals(self):
        lua_root = HERE.parents[2] / "config/common/lua"
        lua = (lua_root / "safe-route-labels.lua").read_text()
        exact, families = lua.split("local access_log_route_families = ", 1)
        self.assertEqual(collector.EXACT_PATHS, set(re.findall(r'\["([^"]+)"\] = true', exact)))
        self.assertEqual(collector.ROUTE_FAMILIES, set(re.findall(r'^  "([^"]+)",$', families, re.MULTILINE)))
        lua = (lua_root / "request-and-logging.hamravesh.lua").read_text()
        self.assertEqual(collector.SPECIAL_PATHS, set(re.findall(r'label = "([^"]+\[REDACTED\])"', lua)))

    def test_runtime_keeps_metadata_and_never_any_raw_text(self):
        self.assertEqual(collector.project_runtime(f"{STAMP} [warning] [config] access_token={KEY}"),
                         {"timestamp": STAMP, "level": "warning", "component": "config"})
        self.assertEqual(collector.project_runtime(f"{STAMP} [info] [secretname] {KEY}"),
                         {"timestamp": STAMP, "level": "info", "component": "other"})
        self.assertIsNone(collector.project_runtime(f"startup configuration printed {KEY}"))
        self.assertIsNone(collector.project_runtime(f"{STAMP} [custom] [config] {KEY}"))

    def test_rejects_malformed_and_nonrecord_stdout(self):
        self.assertIsNone(collector.project_access("{"))
        self.assertIsNone(collector.project_access("[]"))
        self.assertIsNone(collector.project_access('{"timestamp":"' + STAMP + '","response_code":200,"response_code":500}'))
        self.assertIsNone(collector.project_access(json.dumps({**ACCESS, "timestamp": KEY})))
        self.assertIsNone(collector.project_access(json.dumps({**ACCESS, "method": KEY})))


class EventTests(unittest.TestCase):
    def setUp(self):
        self.records = []
        self.log = collector.Collector(lambda stream, result: self.records.append((stream, result)))

    def test_handles_partial_streams_filters_process_and_discards_restart(self):
        self.log.event("PROCESS_LOG_STDOUT", event(line()[:15]))
        self.log.event("PROCESS_LOG_STDOUT", event(line(), process="not-envoy"))
        self.log.event("PROCESS_LOG_STDERR", event(f"{STAMP} [info] [main] {KEY}\n".encode()))
        self.log.event("PROCESS_LOG_STDOUT", event(line()[15:]))
        self.log.event("PROCESS_LOG_STDOUT", event(line()[:15]))
        self.log.event("PROCESS_STATE_STARTING", b"processname:envoy groupname:envoy from_state:EXITED")
        self.log.event("PROCESS_LOG_STDOUT", event(line()[15:], "43"))
        self.assertEqual([stream for stream, _ in self.records], ["runtime", "access"])
        self.assertNotIn(KEY, json.dumps(self.records))

    def test_oversized_and_invalid_utf8_discarded_until_next_line(self):
        self.log.event("PROCESS_LOG_STDOUT", event(b"x" * collector.MAX_LINE))
        self.log.event("PROCESS_LOG_STDOUT", event(line() + b"\xff\n" + line()))
        self.assertEqual(len(self.records), 1)
        self.assertFalse(self.log.buffers["access"].partial)

    def test_writes_private_regular_files_without_following_symlinks(self):
        with tempfile.TemporaryDirectory() as working:
            base = Path(working)
            collector.append_jsonl(base, "access", collector.project_access(line().decode()))
            target = base / "access.jsonl"
            self.assertEqual(target.stat().st_mode & 0o007, 0)
            self.assertEqual(len(target.read_text().splitlines()), 1)
            (base / "runtime.jsonl").symlink_to(target)
            with self.assertRaises(OSError):
                collector.append_jsonl(base, "runtime", {"level": "info"})
            self.assertEqual(len(target.read_text().splitlines()), 1)

    def test_disk_cap_applies_even_when_rotation_does_not_run(self):
        with tempfile.TemporaryDirectory() as working:
            base = Path(working)
            path = base / "access.jsonl"
            limit = 64 * 1024 * 1024
            with path.open("wb") as stream:
                stream.truncate(limit)
            with self.assertRaisesRegex(OSError, "disk budget"):
                collector.append_jsonl(base, "access", {"method": "GET"})
            self.assertEqual(path.stat().st_size, limit)

    def test_protocol_reads_bytes_and_does_not_splice_after_event_loss(self):
        record = line({**ACCESS, "message": "کلید"})
        raw = (
            frame("PROCESS_LOG_STDOUT", 0, event(record[:15]))
            + frame("PROCESS_LOG_STDOUT", 2, event(record[15:] + record))
            + frame("PROCESS_LOG_STDOUT", 3, b"x" * (collector.MAX_EVENT + 1))
            + frame("PROCESS_LOG_STDOUT", 4, event(b"ignored tail\n" + record))
        )
        output = io.StringIO()
        supervisor = types.SimpleNamespace(childutils=types.SimpleNamespace(listener=types.SimpleNamespace(
            ready=lambda: print("READY"), ok=lambda: output.write("RESULT 2\nOK"),
        )))
        with (
            patch.dict(sys.modules, {"supervisor": supervisor}),
            patch("sys.stdin", types.SimpleNamespace(buffer=io.BytesIO(raw))),
            patch.object(collector, "append_jsonl", side_effect=lambda _, stream, result: self.records.append((stream, result))),
            contextlib.redirect_stdout(output),
        ):
            self.assertEqual(collector.main(), 0)
        self.assertEqual(len(self.records), 2)
        self.assertNotIn(KEY, json.dumps(self.records))
        self.assertEqual(output.getvalue(), "READY\nRESULT 2\nOK" * 4 + "READY\n")


if __name__ == "__main__":
    unittest.main()
