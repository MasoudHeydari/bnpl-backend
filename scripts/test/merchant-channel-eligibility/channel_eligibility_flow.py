#!/usr/bin/env python3
"""Merchant purchase channel eligibility."""

from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from lib.merchant_flow import Operation, run_cli

_MERCHANT = "/api/v1/merchant/purchase-channel-eligibilities"
_CHANNEL = "/api/v1/admin/merchant/purchase-channel-eligibilities/{merchant_profile_id}/channels/{purchase_channel}"

OPERATIONS = {
    "list": Operation("GET", _MERCHANT, "merchant"),
    "request": Operation("POST", _MERCHANT, "merchant", (200, 201), ("purchase_channel",), idempotent=True),
    **{
        action: Operation("POST", _CHANNEL + "/" + action, "checker", required=("command_id",))
        for action in ("approve", "reject", "suspend", "revoke")
    },
}

if __name__ == "__main__":
    raise SystemExit(run_cli('Merchant purchase channel eligibility', OPERATIONS))
