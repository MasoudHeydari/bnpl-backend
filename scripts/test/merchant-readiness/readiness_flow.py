#!/usr/bin/env python3
"""Read the official merchant participation and readiness projection."""

from __future__ import annotations

import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from lib.merchant_flow import Operation, run_cli

TITLE = "Merchant local readiness (not sales or settlement authorization)"
OPERATIONS = {
    "status": Operation("GET", "/api/v1/merchant/participation/status", "merchant"),
}


if __name__ == "__main__":
    raise SystemExit(run_cli(TITLE, OPERATIONS))
