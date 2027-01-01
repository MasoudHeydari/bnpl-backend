#!/usr/bin/env python3
"""Resume a fresh, real-API Merchant onboarding with explicit local actors."""

from __future__ import annotations

import argparse
import os
import hashlib
import importlib.util
import json
from pathlib import Path
import re
import sys
from typing import Any
import uuid

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))

from lib import cli_style
from lib.env_config import EnvConfigError, load_suite_env
from lib.merchant_flow import FlowError, FlowSession, add_common_options, read_json_file, secure_output, validate_output

_MODULES = {
    "profile": ("merchant-profile", "merchant_profile_flow"),
    "participation": ("merchant-participation", "participation_flow"),
    "policy": ("merchant-policy", "merchant_policy_flow"),
    "agreement": ("merchant-agreement", "agreement_flow"),
    "authority": ("merchant-agreement", "signing_authority_flow"),
    "financing": ("merchant-financing-eligibility", "financing_eligibility_flow"),
    "channel": ("merchant-channel-eligibility", "channel_eligibility_flow"),
    "terms": ("merchant-commercial-terms", "commercial_terms_flow"),
    "readiness": ("merchant-readiness", "readiness_flow"),
    "terminal": ("merchant-terminal", "terminal_lifecycle_flow"),
}
_POLICY_FAMILIES = {"checkout", "merchant_commission", "merchant_settlement"}
_AGREEMENT_TYPE = "merchant_cooperation"

def load_flows():
    flows = {}
    for key, (directory, file) in _MODULES.items():
        spec = importlib.util.spec_from_file_location(f"bnpl_flow_{key}", ROOT / directory / f"{file}.py")
        if spec is None or spec.loader is None:
            raise FlowError(f"unable to load the {key} operation definitions")
        module = importlib.util.module_from_spec(spec)
        sys.modules[spec.name] = module
        spec.loader.exec_module(module)
        flows[key] = module
    return flows

def object_at(data: dict, key: str) -> dict:
    found = data.get(key)
    if not isinstance(found, dict):
        raise FlowError(f"missing or invalid {key}")
    return found

def uuid_at(data: dict, key: str) -> str:
    try:
        value = uuid.UUID(data[key])
    except (ValueError, TypeError, KeyError, AttributeError):
        raise FlowError(f"{key} must be a UUID") from None
    if not value.int:
        raise FlowError(f"{key} must not be nil")
    return str(value)

def validate(config: dict) -> None:
    for key in ("run_id", "external_merchant_id", "external_outlet_id"):
        uuid_at(config, key)
    codes = config.get("plan_codes")
    if not isinstance(codes, list) or not codes or not all(
        isinstance(code, str) and re.fullmatch(r"[a-z][a-z0-9_]{1,63}", code) for code in codes
    ) or len(codes) != len(set(codes)):
        raise FlowError("plan_codes must contain unique current catalog codes")
    if config.get("commercial_terms_plan_code") not in codes:
        raise FlowError("commercial_terms_plan_code must be one of plan_codes")
    if config.get("channel") not in {"online", "pos"}:
        raise FlowError("channel must be online or pos")
    configs = config.get("policies")
    if not isinstance(configs, list) or not configs or not all(isinstance(entry, dict) for entry in configs):
        raise FlowError("policies must contain the checkout, commission and settlement definitions")
    families = [entry.get("family") for entry in configs]
    if any(not isinstance(name, str) for name in families) or set(families) != _POLICY_FAMILIES:
        raise FlowError("a checkout, merchant_commission and merchant_settlement policy are required")
    for entry in configs:
        for key in ("code", "name", "valid_from", "reason"):
            if not isinstance(entry.get(key), str) or not entry[key].strip():
                raise FlowError(f"each policy needs {key}")
        object_at(entry, "configuration")
        if type(entry.get("priority")) is not int:
            raise FlowError("each policy needs an integer priority")
    if len({(entry["family"], entry["code"]) for entry in configs}) != len(configs):
        raise FlowError("policy codes may not repeat within one family")
    template = object_at(config, "template")
    for key in ("code", "name", "html_body"):
        if not isinstance(template.get(key), str) or not template[key].strip():
            raise FlowError(f"template needs {key}")
    authority = object_at(config, "signing_authority")
    uuid_at(authority, "signer_subject_id")
    for key in ("title", "valid_from", "evidence_source", "evidence_reference", "evidence_pdf_base64"):
        if not isinstance(authority.get(key), str) or not authority[key].strip():
            raise FlowError(f"signing_authority requires real authorized evidence field {key}")
    object_at(config, "commercial_terms")
    if not isinstance(config.get("commercial_reason"), str) or not config["commercial_reason"].strip():
        raise FlowError("commercial_reason is required")

class Onboarding:
    def __init__(self, session: FlowSession, flows: dict, config: dict, *, reviewed_sha: str | None = None):
        validate(config)
        self.session = session
        self.flows = flows
        self.cfg = config
        self.run_id = uuid.UUID(config["run_id"])
        self.reviewed_sha = reviewed_sha
        # Only a hash is stored. Never persist the evidence or config payload.
        digest = hashlib.sha256(json.dumps(config, sort_keys=True, separators=(",", ":")).encode()).hexdigest()
        self.session.bind_workflow(digest)

    def id(self, step: str) -> str:
        return str(uuid.uuid5(self.run_id, step))

    def read(self, group: str, action: str, **params) -> dict:
        return self.session.perform(self.flows[group].OPERATIONS[action], params=params,
                                    label=f"{group}: {action}")

    def mutate(self, step: str, group: str, action: str, *, params=None, body=None) -> dict[str, str]:
        previous = self.session.checkpoint(step)
        if previous is not None:
            print(cli_style.muted(f"SKIP {step}: already acknowledged; API still controls subsequent admission"))
            return previous
        op = self.flows[group].OPERATIONS[action]
        self.session.perform(op, params=params, body=body, label=f"{group}: {action}",
                             replay_key=self.id(step) if op.idempotent or "command_id" in op.required else None)
        captured = {key: self.session.state[key] for key in (op.save or {})}
        self.session.record_checkpoint(step, captured)
        return captured

    def policies(self, profile: str) -> None:
        for index, values in enumerate(self.cfg["policies"], 1):
            name = f"policy.{index}"
            definition = self.id(name + ".definition-id")
            version = self.id(name + ".version-id")
            assignment = self.id(name + ".assignment-id")
            params = {"policy_definition_id": definition, "policy_version_id": version}
            self.mutate(name + ".create", "policy", "create",
                        body={"policy_id": definition, "family_code": values["family"], **{k: values[k] for k in ("code", "name")}})
            self.mutate(name + ".draft", "policy", "create-version", params=params,
                        body={"policy_version_id": version, "version": 1, "configuration": values["configuration"],
                              "conditions": values.get("conditions")})
            if self.session.checkpoint(name + ".publish") is None:
                current = object_at(self.read("policy", "get-version", **params), "data")
                revision = current.get("revision")
                if type(revision) is not int or revision <= 0:
                    raise FlowError("the policy API did not return a revision")
                self.mutate(name + ".publish", "policy", "publish", params=params,
                            body={"expected_revision": revision, "reason": values["reason"]})
            self.mutate(name + ".assign", "policy", "assign",
                        body={"assignment_id": assignment, "policy_version_id": version, "scope": "merchant_profile",
                              "subject_id": profile, **{k: values[k] for k in ("priority", "valid_from", "reason")}})

    def catalog(self) -> dict[str, dict]:
        module = self.flows["financing"]
        payload = self.read("financing", "catalog")
        try:
            result = {}
            for code in self.cfg["plan_codes"]:
                mapped = module.select_plan(payload, code)
                row = next(row for row in payload["data"] if row["plan"]["code"] == code)
                step = f"catalog.{code}"
                previous = self.session.checkpoint(step)
                if previous and previous != mapped:
                    raise FlowError("the published financing plan version changed; do not replay against a different commercial offer")
                self.session.record_checkpoint(step, mapped)
                result[code] = mapped | {"initial": row["selectable_for_initial_participation"] is True}
            return result
        except (ValueError, KeyError, TypeError) as error:
            raise FlowError("not all supplied plan codes resolve to exact current versions") from error

    def agreement(self, profile: str, plans: dict[str, dict]) -> str:
        template = self.cfg["template"]
        created = self.mutate("template.create", "agreement", "create-template",
                              body={"agreement_type": _AGREEMENT_TYPE, "code": template["code"],
                                    "name": template["name"]})
        tpl = {"agreement_template_id": created["agreement_template_id"], "version": 1}
        self.mutate("template.version", "agreement", "create-version", params=tpl,
                    body={"html_body": template["html_body"]})
        self.mutate("template.publish", "agreement", "publish-template", params=tpl)
        self.mutate("template.activate", "agreement", "activate-template", params=tpl, body={"version": 1})
        issued = self.mutate("agreement.generate", "agreement", "generate",
                             body={"template_code": template["code"], "agreement_type": _AGREEMENT_TYPE,
                                   "merchant_profile_id": profile, "guaranteed_limit_currency": "IRR",
                                   "required_acceptance_count": 1, "merchant_terms":
                                   {"financing_plan_ids": [p["financing_plan_id"] for p in plans.values()],
                                    "purchase_channels": [self.cfg["channel"]]}})
        agreement = issued["agreement_id"]
        authority = self.cfg["signing_authority"]
        grant = self.mutate("authority.submit", "authority", "submit",
                            body={**authority, "party_type": "merchant", "party_id": profile,
                                  "scope": {"version": 1, "agreement_type": _AGREEMENT_TYPE}})
        self.mutate("authority.validate", "authority", "validate", params=grant)
        self.mutate("authority.approve", "authority", "approve", params=grant)

        if self.session.checkpoint("agreement.accept") is None:
            current = object_at(self.read("agreement", "get", agreement_id=agreement), "data")
            document = object_at(current, "agreement")
            sha = document.get("document_sha256")
            version = document.get("template_version")
            if not isinstance(sha, str) or not re.fullmatch(r"[a-fA-F0-9]{64}", sha) or type(version) is not int:
                raise FlowError("signed document checksum or version is unavailable")
            # The checksum refers to the document the authorized signer actually reviewed.
            if (self.reviewed_sha or "").lower() != sha.lower():
                print(f"Canonical agreement SHA-256: {sha}")
                if self.session.non_interactive:
                    raise FlowError("review the PDF with the independent agreement document flow, then pass its SHA-256 with --reviewed-document-sha256")
                entered = input("After reviewing the agreement PDF, type its full SHA-256: ").strip()
                if entered.lower() != sha.lower():
                    raise FlowError("the reviewed checksum does not match; no acceptance was sent")
            self.mutate("agreement.accept", "agreement", "accept", params=issued,
                        body={"document_sha256": sha, "template_version": version})
        return agreement

    def approval(self, profile: str, plans: dict[str, dict], agreement: str, readiness: dict) -> None:
        channel = self.cfg["channel"]
        status = object_at(readiness, "readiness")
        if status.get("commercial_terms_ready") is True and self.session.checkpoint("terms.propose") is None:
            raise FlowError("this merchant already has commercial terms; the fresh onboarding flow will not alter them")
        for code, plan in plans.items():
            catalog = self.read("financing", "catalog")
            module = self.flows["financing"]
            try:
                mapped = module.select_plan(catalog, code)
            except (ValueError, KeyError, TypeError) as error:
                raise FlowError("commercial eligible plan no longer resolves") from error
            if mapped != {key: plan[key] for key in ("financing_plan_id", "financing_plan_version_id")}:
                raise FlowError("published financing version changed during onboarding; re-evaluate the workflow")
            rows = [row for row in catalog["data"] if row["plan"]["code"] == code]
            requestable = rows[0].get("rule", {}).get("requestable") is True
            if requestable:
                self.mutate(f"financing.{code}.request", "financing", "request",
                            body={"financing_plan_code": code, "financing_plan_version_id": plan["financing_plan_version_id"]})
            self.mutate(f"financing.{code}.approve", "financing", "approve",
                        params={"merchant_profile_id": profile, **plan},
                        body={"financing_plan_version_id": plan["financing_plan_version_id"]})
        self.mutate("channel.request", "channel", "request", body={"purchase_channel": channel})
        self.mutate("channel.approve", "channel", "approve",
                    params={"purchase_channel": channel, "merchant_profile_id": profile})
        chosen = plans[self.cfg["commercial_terms_plan_code"]]
        proposal = self.mutate("terms.propose", "terms", "propose", params={"merchant_profile_id": profile},
                               body={"agreement_id": agreement, "purchase_channel": channel, "terms": {("max_purchase_amount_minor" if k == "max_amount_minor" else k): v for k, v in self.cfg["commercial_terms"].items()},
                                     "reason": self.cfg["commercial_reason"],
                                     "financing_plan_version_id": chosen["financing_plan_version_id"]})
        self.mutate("terms.approve", "terms", "approve",
                    params={"merchant_profile_id": profile, **proposal}, body={"reason": self.cfg["commercial_reason"]})

    def run(self, *, until: str, credential_output: Path | None) -> None:
        merchant = uuid_at(self.cfg, "external_merchant_id")
        outlet = uuid_at(self.cfg, "external_outlet_id")
        channel = self.cfg["channel"]
        status = object_at(self.read("readiness", "status"), "data")
        if self.session.checkpoint("participation.submit") is None and (
            object_at(status, "merchant_profile").get("exists") or object_at(status, "participation").get("exists")
        ):
            # On a lost submit response the same command must be replayable. Its
            # resulting external ownership is checked via the authorized admin GET.
            if not self.session.command_pending(self.id("participation.submit")):
                raise FlowError("this workspace is not fresh; use independent operations for existing merchants")
        self.session.remember("external_merchant_id", merchant)
        self.session.remember("external_outlet_id", outlet)
        plans = self.catalog()
        if until == "preflight":
            return
        initial = [code for code, item in plans.items() if item["initial"]]
        if not initial and self.session.checkpoint("participation.submit") is None:
            raise FlowError("at least one selected plan must permit initial participation")
        submitted = self.mutate("participation.submit", "participation", "admin-submit",
                                body={"external_merchant_id": merchant, "requested_financing_plan_codes": initial,
                                      "requested_purchase_channels": [channel], "requested_external_outlet_ids": [outlet]})
        request = object_at(self.read("participation", "admin-get", **submitted), "data")
        if isinstance(request.get("request"), dict):
            request = request["request"]
        if uuid_at(request, "external_merchant_id") != merchant:
            raise FlowError("the submitted workspace does not match the supplied external merchant; no review was sent")
        workspace = object_at(object_at(self.read("readiness", "status"), "data"), "participation")
        if workspace.get("request_id") != submitted["participation_request_id"]:
            raise FlowError("the Merchant fixture actor does not see the onboarding request; no review was sent")
        self.mutate("participation.review", "participation", "review", params=submitted)
        approved = self.mutate("participation.approve", "participation", "approve", params=submitted)
        profile = approved["merchant_profile_id"]
        self.policies(profile)
        agreement = self.agreement(profile, plans)
        self.mutate("participation.activate", "participation", "activate",
                    params=submitted, body={"external_outlet_id": outlet})
        self.approval(profile, plans, agreement, status)
        state = object_at(self.read("readiness", "status"), "data")
        readiness = object_at(state, "readiness")
        if readiness.get("local_ready") is not True:
            raise FlowError("local readiness is not confirmed; inspect returned blockers and next actions")
        print(cli_style.warn("Local readiness is not sales or settlement authorization."))
        if until == "readiness":
            return
        if self.session.checkpoint("terminal.provision") is not None:
            print(cli_style.muted("SKIP terminal.provision: already acknowledged; use Terminal Get for current state"))
            return
        if credential_output is None:
            raise FlowError("terminal provisioning requires an explicit new private --credential-output file")
        validate_output(credential_output)
        operation = self.flows["terminal"].OPERATIONS["provision"]
        response = self.session.perform(operation, params={"external_outlet_id": outlet}, body={"purchase_channel": channel},
                                        label="Provision terminal and write the issued key privately",
                                        replay_key=self.id("terminal.provision"))
        credential = object_at(response, "data").get("api_key")
        if not isinstance(credential, str) or not credential:
            raise FlowError("terminal API did not return an issuance credential; never rotate an existing key automatically")
        secure_output(credential_output, (credential + "\n").encode())
        self.session.record_checkpoint("terminal.provision", {"terminal_id": self.session.state["terminal_id"]})

def main(argv=None) -> int:
    try:
        argv = load_suite_env(__file__, argv)
    except EnvConfigError as error:
        print(str(error), file=sys.stderr)
        return 2
    parser = argparse.ArgumentParser(description=__doc__)
    add_common_options(parser)
    parser.add_argument("--config", type=Path, default=os.getenv("BNPL_ONBOARDING_CONFIG"), help="Private onboarding JSON with approved business inputs")
    parser.add_argument("--until", choices=("preflight", "readiness", "terminal"), default="terminal")
    parser.add_argument("--credential-output", type=Path)
    parser.add_argument("--reviewed-document-sha256", help="SHA-256 of the canonical PDF reviewed by the signer")
    args = parser.parse_args(argv)
    session = None
    try:
        if not args.config:
            raise FlowError("onboarding requires --config or BNPL_ONBOARDING_CONFIG")
        if not args.state_file:
            raise FlowError("onboarding requires --state-file (or BNPL_FLOW_STATE_FILE)")
        session = FlowSession.from_args(args)
        config = read_json_file(args.config, "onboarding config")
        Onboarding(session, load_flows(), config, reviewed_sha=args.reviewed_document_sha256).run(until=args.until, credential_output=args.credential_output)
        return 0
    except (FlowError, EOFError, KeyboardInterrupt) as error:
        print(cli_style.err(str(error) or "stopped"), file=sys.stderr)
        return 1
    finally:
        if session is not None:
            session.summary()

if __name__ == "__main__":
    raise SystemExit(main())
