#!/usr/bin/env python3
"""Read gateway-authorized BNPL Merchant Service projections."""

from __future__ import annotations

import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from lib.merchant_flow import Operation, run_cli

TITLE = "Merchant profile and authorized outlet views"
OPERATIONS = {
    "profile": Operation(
        "GET", "/api/v1/merchant", "merchant",
        save={"external_merchant_id": "data.external_merchant_id"},
    ),
    "outlets": Operation(
        "GET", "/api/v1/merchant/outlets", "merchant",
        query=("pagination", "limit", "page", "after_id", "after_created_at"),
    ),
}


if __name__ == "__main__":
    raise SystemExit(run_cli(TITLE, OPERATIONS))
