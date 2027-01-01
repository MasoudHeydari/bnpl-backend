#!/usr/bin/env python3
"""Checkout, commission and settlement policy lifecycles."""

from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from lib.merchant_flow import Operation, run_cli

_DEFINITIONS = "/api/v1/admin/policies"
_POLICY = _DEFINITIONS + "/{policy_definition_id}"
_VERSION = _POLICY + "/versions/{policy_version_id}"
_ASSIGN = "/api/v1/admin/policies/assignments"

OPERATIONS = {
    "list": Operation("GET", _DEFINITIONS, "checker"),
    "get": Operation("GET", _POLICY, "checker"),
    "create": Operation(
        "POST", _DEFINITIONS, "maker", required=("policy_id", "family_code", "code", "name"),
        save={"policy_definition_id": "data.id"},
    ),
    "list-versions": Operation("GET", _POLICY + "/versions", "checker"),
    "get-version": Operation("GET", _VERSION, "checker"),
    "create-version": Operation(
        "POST", _POLICY + "/versions", "maker", required=("policy_version_id", "command_id", "version", "configuration"),
        save={"policy_version_id": "data.id"},
    ),
    "edit-draft": Operation(
        "PUT", _VERSION, "maker", required=("command_id", "expected_revision", "configuration"),
    ),
    "publish": Operation(
        "POST", _VERSION + "/publish", "checker", required=("command_id", "expected_revision", "reason"),
    ),
    "list-assignments": Operation("GET", _ASSIGN, "checker"),
    "assign": Operation(
        "POST", _ASSIGN, "checker",
        required=("assignment_id", "policy_version_id", "scope", "subject_id", "priority", "valid_from", "reason"),
        save={"policy_assignment_id": "data.id"},
    ),
    "expire-assignment": Operation(
        "PUT", _ASSIGN + "/{policy_assignment_id}/expiration", "checker",
        required=("command_id", "valid_until", "reason"),
    ),
}

if __name__ == "__main__":
    raise SystemExit(run_cli('Checkout, commission and settlement policy lifecycles', OPERATIONS))
