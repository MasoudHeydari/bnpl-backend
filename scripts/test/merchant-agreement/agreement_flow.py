#!/usr/bin/env python3
"""Merchant cooperation agreement and template workflow."""

from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from lib.merchant_flow import Operation, run_cli


_TEMPLATE = "/api/v1/admin/agreementtemplates"
_ITEM = _TEMPLATE + "/{agreement_template_id}"
_ADMIN = "/api/v1/admin/agreements"
_MERCHANT = "/api/v1/merchant/agreements"

OPERATIONS = {
    "list-templates": Operation("GET", _TEMPLATE, "maker"),
    "get-template": Operation("GET", _ITEM, "maker"),
    "create-template": Operation(
        "POST", _TEMPLATE, "maker", (201,), ("agreement_type", "code", "name"),
        save={"agreement_template_id": "data.id"}, idempotent=True,
    ),
    "create-version": Operation("POST", _ITEM + "/versions", "maker", (201,), ("html_body",), idempotent=True),
    "publish-template": Operation("POST", _ITEM + "/versions/{version}/publish", "checker", idempotent=True),
    "activate-template": Operation("POST", _ITEM + "/activate", "checker", required=("version",), idempotent=True),
    "generate": Operation(
        "POST", _ADMIN + "/generate", "maker", (200, 201),
        required=("agreement_type", "command_id", "required_acceptance_count", "template_code",
                  "merchant_profile_id", "merchant_terms"),
        save={"agreement_id": "data.agreement.id"},
    ),
    "admin-list": Operation("GET", _ADMIN, "maker"),
    "admin-get": Operation("GET", _ADMIN + "/{agreement_id}", "maker"),
    "admin-document": Operation(
        "GET", _ADMIN + "/{agreement_id}/document", "maker", sensitive_response=True, document=True,
    ),
    "list": Operation("GET", _MERCHANT, "signer"),
    "get": Operation("GET", _MERCHANT + "/{agreement_id}", "signer"),
    "document": Operation(
        "GET", _MERCHANT + "/{agreement_id}/document", "signer", sensitive_response=True, document=True,
    ),
    "accept": Operation(
        "POST", _MERCHANT + "/{agreement_id}/accept", "signer",
        required=("command_id", "document_sha256", "template_version"),
    ),
    "activate": Operation("POST", _ADMIN + "/{agreement_id}/activate", "checker", required=("command_id",)),
    "expire": Operation("POST", _ADMIN + "/{agreement_id}/expire", "checker", required=("command_id",)),
    "terminate": Operation("POST", _ADMIN + "/{agreement_id}/terminate", "checker", required=("command_id",)),
}


if __name__ == "__main__":
    raise SystemExit(run_cli('Merchant cooperation agreement and template workflow', OPERATIONS))
