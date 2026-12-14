#!/usr/bin/env python3
"""Evidence-backed merchant signing authority lifecycle."""

from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from lib.merchant_flow import Operation, run_cli


_AUTH = "/api/v1/admin/signingauthorities"
_ITEM = _AUTH + "/{signing_authority_id}"
_REVIEW = ("command_id",)

OPERATIONS = {
    "list": Operation("GET", _AUTH + "?party_type=merchant&party_id={merchant_profile_id}", "maker"),
    "get": Operation("GET", _ITEM, "maker"),
    "submit": Operation(
        "POST", _AUTH, "maker", (201,),
        ("command_id", "signer_subject_id", "party_type", "party_id", "scope", "title", "valid_from",
         "evidence_source", "evidence_reference", "evidence_pdf_base64"),
        save={"signing_authority_id": "data.id"},
    ),
    "document": Operation("GET", _ITEM + "/document", "maker", sensitive_response=True, document=True),
    "validate": Operation("POST", _ITEM + "/validate", "validator", required=_REVIEW),
    **{
        action: Operation("POST", _ITEM + "/" + action, "checker", required=_REVIEW)
        for action in ("approve", "reject", "revoke", "expire")
    },
}


if __name__ == "__main__":
    raise SystemExit(run_cli('Evidence-backed merchant signing authority lifecycle', OPERATIONS))
