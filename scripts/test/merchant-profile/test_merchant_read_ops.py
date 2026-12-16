"""Exercise read CLI entry points over an isolated synthetic loopback server."""

import json
import os
import subprocess
import sys
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

TEST_SCRIPTS = Path(__file__).resolve().parents[1]
CONTRACT_ID = "12345678-1234-4234-a234-123456789abc"
ADMIN = "b0000000-0000-4000-8000-000000000001"
MERCHANT = "b0000000-0000-4000-8000-000000000002"


class MerchantReadOpsTests(unittest.TestCase):
    def test_registered_resource_shapes_and_actor_selection(self):
        seen = []

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self):
                seen.append((
                    self.path, self.headers.get("X-Auth-Subject-Id"), self.headers.get("X-Auth-Permissions"),
                    self.headers.get("X-Auth-Outlet-Scope"), self.headers.get("Authorization"),
                ))
                if self.path.endswith("/status"):
                    data = {
                        "participation": {"exists": False},
                        "readiness": {"local_ready": False, "settlement_readiness": "unknown"},
                        "blockers": [{"code": "SETTLEMENT_READINESS_UNCONFIRMED"}],
                        "next_actions": [],
                    }
                elif self.path.endswith("/outlets"):
                    data = []
                else:
                    data = {"status": "synthetic-fixture"}
                raw = json.dumps({"data": data}).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

            def log_message(self, _format, *_args):
                pass

        with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server:
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            try:
                env = {
                    **os.environ,
                    "BNPL_BASE_URL": f"http://127.0.0.1:{server.server_port}",
                    "BNPL_MERCHANT_SUBJECT_ID": MERCHANT,
                    "BNPL_ADMIN_SUBJECT_ID": ADMIN,
                    "BNPL_TEST_CONTEXT_ID": "b0000000-0000-4000-8000-000000000003",
                    "BNPL_TEST_TENANT_ID": "b0000000-0000-4000-8000-000000000004",
                    "BNPL_EXTERNAL_MERCHANT_ID": "b0000000-0000-4000-8000-000000000005",
                    "BNPL_MERCHANT_OUTLET_SCOPE": "ALL_OUTLETS",
                    "BNPL_MERCHANT_OUTLET_IDS": "[]",
                    "PYTHONPATH": str(TEST_SCRIPTS),
                    "BNPL_FLOW_STATE_FILE": "",
                }

                def run(relative, *args):
                    completed = subprocess.run(
                        [sys.executable, "-B", "-c",
                         "import runpy, sys; from unittest.mock import patch; "
                         "sys.argv = sys.argv[1:]; "
                         "patch('lib.merchant_flow.verify_test_listener').start(); "
                         "runpy.run_path(sys.argv[0], run_name='__main__')",
                         str(TEST_SCRIPTS / relative), "--non-interactive", *args],
                        env=env, capture_output=True, text=True, timeout=15,
                    )
                    self.assertEqual(completed.returncode, 0, completed.stderr)
                    for token in (ADMIN, MERCHANT):
                        self.assertNotIn(token, completed.stdout + completed.stderr)
                    return completed.stdout

                output = run("merchant-readiness/readiness_flow.py", "status")
                self.assertIn("SETTLEMENT_READINESS_UNCONFIRMED", output)
                run("merchant-profile/merchant_profile_flow.py", "outlets")
                run("merchant-settlement/merchant_settlement_flow.py", "merchant-plan",
                    "--param", f"contract_id={CONTRACT_ID}")
                run("merchant-settlement/merchant_settlement_flow.py", "admin-commission",
                    "--param", f"contract_id={CONTRACT_ID}")
            finally:
                server.shutdown()
                thread.join(timeout=5)

        self.assertEqual(seen, [
            ("/api/v1/merchant/participation/status", MERCHANT, "bnpl:merchant:participations:read:merchant", "ALL_OUTLETS", None),
            ("/api/v1/merchant/outlets", MERCHANT, "bnpl:outlets:read:merchant", "ALL_OUTLETS", None),
            (f"/api/v1/merchant/contracts/{CONTRACT_ID}/settlement-plan", MERCHANT, "bnpl:merchantsettlements:read:merchant", "ALL_OUTLETS", None),
            (f"/api/v1/admin/contracts/{CONTRACT_ID}/merchant-commission", ADMIN, "bnpl:merchantcommissions:read:any", None, None),
        ])
