#!/usr/bin/env python3
"""Merchant participation and activation."""

from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from lib.merchant_flow import Operation, run_cli

_MERCHANT = "/api/v1/merchant/participation-requests"
_ADMIN = "/api/v1/admin/merchant/participation-requests"
_ITEM = _ADMIN + "/{participation_request_id}"
_SUBMIT = ("command_id", "requested_financing_plan_codes", "requested_purchase_channels")
_REQUEST = {"participation_request_id": "data.request.id"}

OPERATIONS = {
    "submit": Operation("POST", _MERCHANT, "merchant", (200, 201), _SUBMIT, save=_REQUEST),
    "admin-submit": Operation(
        "POST", _ADMIN, "maker", (200, 201), _SUBMIT + ("external_merchant_id",), save=_REQUEST
    ),
    "list": Operation("GET", _MERCHANT, "merchant"),
    "get": Operation("GET", _MERCHANT + "/{participation_request_id}", "merchant"),
    "status": Operation("GET", "/api/v1/merchant/participation/status", "merchant"),
    "admin-list": Operation("GET", _ADMIN, "checker"),
    "admin-get": Operation("GET", _ITEM, "checker"),
    "review": Operation("POST", _ITEM + "/review", "checker", idempotent=True),
    "approve": Operation(
        "POST", _ITEM + "/approve", "checker",
        required=("command_id",), save={"merchant_profile_id": "data.merchant_profile_id"},
    ),
    "reject": Operation("POST", _ITEM + "/reject", "checker", required=("command_id",)),
    "activate": Operation("POST", _ITEM + "/activate", "checker", required=("external_outlet_id",), idempotent=True),
    "suspend": Operation("POST", _ITEM + "/suspend", "checker", idempotent=True),
}

if __name__ == "__main__":
    raise SystemExit(run_cli('Merchant participation and activation', OPERATIONS))
