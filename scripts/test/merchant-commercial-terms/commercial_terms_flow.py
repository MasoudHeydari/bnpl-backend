#!/usr/bin/env python3
"""Merchant commercial terms independent maker/checker lifecycle."""

from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from lib.merchant_flow import Operation, run_cli


_PROPOSALS = "/api/v1/admin/policy/merchant-commercial-terms/merchants/{merchant_profile_id}/proposals"
_REVIEW = _PROPOSALS + "/{commercial_terms_proposal_id}/review"

OPERATIONS = {
    "propose": Operation(
        "POST", _PROPOSALS, "maker", (200, 201),
        ("command_id", "agreement_id", "financing_plan_version_id", "channel", "terms", "reason"),
        save={"commercial_terms_proposal_id": "data.proposal_id"},
    ),
    "approve": Operation(
        "POST", _REVIEW, "checker", required=("command_id", "reason"), defaults={"approve": True},
    ),
    "reject": Operation(
        "POST", _REVIEW, "checker", required=("command_id", "reason"), defaults={"approve": False},
    ),
}


if __name__ == "__main__":
    raise SystemExit(run_cli('Merchant commercial terms independent maker/checker lifecycle', OPERATIONS))
