"""Exercise read CLI entry points over an isolated synthetic loopback server."""

import json
import os
import subprocess
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

TEST_SCRIPTS = Path(__file__).resolve().parents[1]
CONTRACT_ID = "12345678-1234-4234-a234-123456789abc"
ADMIN_TOKEN = "synthetic.admin.jwt"
MERCHANT_TOKEN = "synthetic.merchant.jwt"


class MerchantReadOpsTests(unittest.TestCase):
    def test_registered_resource_shapes_and_actor_selection(self):
        seen = []

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self):
                seen.append((self.path, self.headers.get("Authorization"), self.headers.get("X-Auth-Subject-Id")))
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
                    "BNPL_MERCHANT_JWT": MERCHANT_TOKEN,
                    "BNPL_ADMIN_JWT": ADMIN_TOKEN,
                    "BNPL_FLOW_STATE_FILE": "",
                }

                def run(relative, *args):
                    completed = subprocess.run(
                        [str(TEST_SCRIPTS / relative), "--non-interactive", *args],
                        env=env, capture_output=True, text=True, timeout=15,
                    )
                    self.assertEqual(completed.returncode, 0, completed.stderr)
                    for token in (ADMIN_TOKEN, MERCHANT_TOKEN):
                        self.assertNotIn(token, completed.stdout + completed.stderr)
                    return completed.stdout

                output = run("merchant-readiness/run_readiness_flow.sh", "status")
                self.assertIn("SETTLEMENT_READINESS_UNCONFIRMED", output)
                run("merchant-profile/run_merchant_profile_flow.sh", "outlets")
                run("merchant-settlement/run_merchant_settlement_flow.sh", "merchant-plan",
                    "--param", f"contract_id={CONTRACT_ID}")
                run("merchant-settlement/run_merchant_settlement_flow.sh", "admin-commission",
                    "--param", f"contract_id={CONTRACT_ID}")
            finally:
                server.shutdown()
                thread.join(timeout=5)

        self.assertEqual(seen, [
            ("/api/v1/merchant/participation/status", f"Bearer {MERCHANT_TOKEN}", None),
            ("/api/v1/merchant/outlets", f"Bearer {MERCHANT_TOKEN}", None),
            (f"/api/v1/merchant/contracts/{CONTRACT_ID}/settlement-plan", f"Bearer {MERCHANT_TOKEN}", None),
            (f"/api/v1/admin/contracts/{CONTRACT_ID}/merchant-commission", f"Bearer {ADMIN_TOKEN}", None),
        ])
