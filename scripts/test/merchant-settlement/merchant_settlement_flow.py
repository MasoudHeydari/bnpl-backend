#!/usr/bin/env python3
"""Read persisted contract commission and settlement without creating effects."""

from __future__ import annotations

import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from lib.merchant_flow import Operation, run_cli

TITLE = "Merchant commission and settlement (read only)"
OPERATIONS = {
    "merchant-commission": Operation("GET", "/api/v1/merchant/contracts/{contract_id}/commission", "merchant"),
    "merchant-plan": Operation("GET", "/api/v1/merchant/contracts/{contract_id}/settlement-plan", "merchant"),
    "admin-commission": Operation("GET", "/api/v1/admin/contracts/{contract_id}/merchant-commission", "admin"),
    "admin-plan": Operation("GET", "/api/v1/admin/contracts/{contract_id}/merchant-settlement-plan", "admin"),
}


if __name__ == "__main__":
    raise SystemExit(run_cli(TITLE, OPERATIONS))
