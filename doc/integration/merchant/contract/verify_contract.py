#!/usr/bin/env python3
"""Compile all three protos; verify fixture payloads and the documented schema constraints."""
import json
from datetime import datetime
from pathlib import Path
import re
import subprocess
import tempfile
import uuid
import yaml

ROOT = Path(__file__).resolve().parent
PARTICIPATION = "parstis/merchant/participation/v1/merchant_participation.proto"

def fixture(name):
    return json.loads((ROOT / "examples" / (name + ".json")).read_text())

def check(value, spec, resolve=lambda ref: None):
    for branch in spec.get("allOf", []):
        check(value, branch, resolve)
    if "if" in spec:
        if matches(value, spec["if"], resolve):
            check(value, spec.get("then", {}), resolve)
        else:
            check(value, spec.get("else", {}), resolve)
    if "not" in spec:
        assert not matches(value, spec["not"], resolve)
    if "$ref" in spec:
        return check(value, resolve(spec["$ref"]), resolve)
    if "anyOf" in spec:
        for child in spec["anyOf"]:
            try:
                check(value, child, resolve)
                return
            except (AssertionError, ValueError):
                continue
        raise AssertionError("no matching branch")
    types = {"object": dict, "array": list, "integer": int, "string": str, "null": type(None), "boolean": bool}
    declared = spec.get("type")
    if declared:
        assert type(value) in [types[t] for t in ([declared] if isinstance(declared, str) else declared)]
    if "const" in spec:
        assert value == spec["const"] and type(value) is type(spec["const"])
    if "enum" in spec:
        assert value in spec["enum"]
    if isinstance(value, dict):
        props = spec.get("properties", {})
        assert all(k in value for k in spec.get("required", []))
        if spec.get("additionalProperties") is False:
            assert set(value) <= set(props)
        for k in value.keys() & props.keys():
            check(value[k], props[k], resolve)
    if isinstance(value, list) and "items" in spec:
        for item in value:
            check(item, spec["items"], resolve)
    if isinstance(value, str):
        assert spec.get("minLength", 0) <= len(value) <= spec.get("maxLength", len(value))
        if "pattern" in spec:
            assert re.search(spec["pattern"], value)
        if spec.get("format") == "date-time":
            datetime.fromisoformat(value.replace("Z", "+00:00"))
        if spec.get("format") == "uuid":
            assert str(uuid.UUID(value)) == value
    if type(value) is int:
        assert spec.get("minimum", value) <= value <= spec.get("maximum", value)

def matches(value, spec, resolve=lambda ref: None):
    try:
        check(value, spec, resolve)
        return True
    except (AssertionError, ValueError):
        return False

# Render ProtoJSON fixtures as text format and round-trip through protoc.
def proto_text(obj):
    numeric = {"owner_version", "declaration_revision", "max_amount_minor", "max_tenure_months",
               "aggregate_version", "merchant_aggregate_version", "outlet_aggregate_version",
               "participation_aggregate_version"}
    symbols = {"status", "commercial_status", "presences"}
    out = []
    for name, values in obj.items():
        key = re.sub(r"([A-Z])", lambda m: "_" + m[0].lower(), name)
        for value in values if isinstance(values, list) else [values]:
            if isinstance(value, dict):
                out.append(f"{key} {{ {proto_text(value)} }}")
            elif key in numeric or key in symbols and isinstance(value, str) and value.startswith(("PARTICIPATION_STATUS_", "OPERATIONAL_STATUS_", "OUTLET_PRESENCE_")):
                out.append(f"{key}: {value}")
            else:
                out.append(f"{key}: {json.dumps(value, ensure_ascii=False)}")
    return "\n".join(out)

for name, schema_name in [
    ("participation", "participation-request"),
    ("merchant-lifecycle", "merchant-lifecycle"),
    ("outlet-lifecycle", "outlet-lifecycle"),
    ("participation-suspended", "participation-lifecycle"),
    ("participation-reactivated", "participation-lifecycle"),
]:
    schema = json.loads((ROOT / "kafka" / (schema_name + ".schema.json")).read_text())
    event = fixture(name + "-event")
    check(event, schema)
    assert not matches(dict(event, environment="obsolete"), schema)
    if schema_name == "participation-lifecycle":
        assert not matches(dict(event, status="REJECTED"), schema)
        assert not matches(dict(event, event_type="merchant_business_line_participation_changed"), schema)

headers = fixture("workspace-headers")
def workspace(h):
    m, s, l = tuple(h[k] for k in ("x-auth-merchant-id", "x-auth-outlet-scope", "x-auth-outlet-ids"))
    assert str(uuid.UUID(m)) == m
    ids = json.loads(l)
    assert type(ids) is list and all(str(uuid.UUID(x)) == x for x in ids)
    assert len(ids) == len(set(ids))
    assert s in ("ALL_OUTLETS", "SELECTED_OUTLETS") and (s != "ALL_OUTLETS" or not ids)
    return s, ids

for h in headers.values():
    workspace(h)
assert workspace(headers["all"]) == ("ALL_OUTLETS", [])
assert workspace(headers["none"]) == ("SELECTED_OUTLETS", [])
for bad in [dict(headers["selected"], **{"x-auth-outlet-scope":"ALL_OUTLETS"}),
            dict(headers["selected"], **{"x-auth-outlet-ids":"not-json"}),
            {k:v for k,v in headers["none"].items() if k != "x-auth-outlet-ids"}]:
    try:
        workspace(bad)
    except (AssertionError, ValueError, KeyError):
        pass
    else:
        raise AssertionError("invalid workspace headers accepted")

fsm = json.loads((ROOT / "state-machine.json").read_text())
assert fsm["callback"]["READY"] == ["SUSPENDED"]
assert fsm["callback"]["SUSPENDED"] == ["READY"]
assert fsm["callback_when_declaration_revision_zero"] == ["CHANGES_REQUESTED"]
assert not fsm["callback"]["REJECTED"]
zero = fixture("get-participation-incomplete.response")
zero_report = fixture("report-participation-incomplete.request")
assert zero["participation"]["declarationRevision"] == zero_report["declarationRevision"] == "0"
assert "selfDeclaration" not in zero and not zero_report.get("externalAccountReference")
assert {x["field"] for x in zero_report["issues"]} == {"max_amount_minor", "currency", "max_tenure_months"}
outlet = fixture("get-outlet.response")
assert outlet["aggregateVersion"] == outlet["bnpl"]["versions"]["outletAggregateVersion"]

api = yaml.safe_load((ROOT / "openapi.yaml").read_text())
schemas = api["components"]["schemas"]
path, methods = next(iter(api["paths"].items()))
assert path == "/api/v1/merchant-onboarding/bnpl/participations/{requestId}/self-declaration"
op = methods["put"]
for obj, spec in [
    (fixture("correction.request"), op["requestBody"]["content"]["application/json"]["schema"]),
    (fixture("correction.response"), op["responses"]["200"]["content"]["application/json"]["schema"]),
]:
    check(obj, spec, lambda ref: schemas[ref.split("/")[-1]])

with tempfile.TemporaryDirectory() as output:
    proto = ROOT / "proto"
    files = [str(f.relative_to(proto)) for f in sorted(proto.rglob("*.proto"))]
    assert len(files) == 3
    subprocess.run(["protoc", "-I", str(proto), "--include_imports", "--descriptor_set_out=" + output + "/contract.pb", "--java_out=" + output, *files], check=True)
    source = (proto / PARTICIPATION).read_text()
    assert re.findall(r"^  rpc (\w+)\(", source, flags=re.M) == ["GetParticipationRequest", "ReportParticipationProgress"]
    snapshot = source.partition("message ParticipationSnapshot {")[2]
    fields = {name: int(number) for name, number in re.findall(r"\b(\w+)\s*=\s*(\d+);", snapshot)}
    assert fields == dict(request_id=1, business_line_code=2, status=4, owner_version=5, external_account_reference=6, issues=7, credential_management_owner=8, declaration_revision=9, aggregate_version=10)
    assert not re.search(r"\b(environment|reserved)\b", snapshot, flags=re.I)
    for name, message in [
        ("get-participation.response", "GetParticipationRequestResponse"),
        ("report-participation.request", "ReportParticipationProgressRequest"),
        ("report-participation-ready.request", "ReportParticipationProgressRequest"),
        ("get-participation-incomplete.response", "GetParticipationRequestResponse"),
        ("report-participation-incomplete.request", "ReportParticipationProgressRequest"),
        ("get-merchant.response", "MerchantReference"),
        ("get-outlet.response", "OutletReference"),
    ]:
        kind = "reference" if message.endswith("Reference") else "participation"
        protofile = f"parstis/merchant/{kind}/v1/merchant_{kind}.proto"
        tag = f"parstis.merchant.{kind}.v1." + message
        cmd = ["protoc", "-I", str(proto)]
        data = subprocess.check_output(cmd + ["--encode=" + tag, protofile], input=proto_text(fixture(name)).encode())
        decoded = subprocess.check_output(cmd + ["--decode=" + tag, protofile], input=data)
        assert decoded and b"environment:" not in decoded
print("PASS: all protos compiled; gRPC fixtures round-tripped; Kafka, OpenAPI, Workspace and state-machine fixture checks passed")
