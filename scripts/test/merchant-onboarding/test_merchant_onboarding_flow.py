"""Offline contract and resumability tests for the composition layer."""

import contextlib
import hashlib
import io
import tempfile
import unittest
import uuid

from merchant_onboarding_flow import Onboarding, load_flows, FlowError


def uid():
    return str(uuid.uuid4())


class MemorySession:
    """A test double for the shared client; other tests use real loopback HTTP."""

    def __init__(self, flows, merchant, outlet):
        self.flows = flows
        self.state = {}
        self.steps = {}
        self.calls = []
        self.merchant = merchant
        self.outlet = outlet
        self.plan = uid()
        self.version = uid()
        self.doc = hashlib.sha256(b"checked offline test document").hexdigest()
        self.ready = False
        self.non_interactive = True
        self.lut = {id(op): (group, name) for group, module in flows.items()
                    for name, op in module.OPERATIONS.items()}

    def bind_workflow(self, _):
        pass

    def command_pending(self, _):
        return False

    def checkpoint(self, key):
        return self.steps.get(key)

    def record_checkpoint(self, key, ids):
        self.steps[key] = ids

    def remember(self, key, val):
        self.state[key] = val

    def perform(self, op, *, params=None, body=None, **kwargs):
        group, name = self.lut[id(op)]
        self.calls.append((group, name, params, body, kwargs))
        for key in op.save or {}:
            self.state[key] = {
                "financing_plan_id": self.plan, "financing_plan_version_id": self.version,
                "terminal_id": "1001",
            }.get(key, uid())
        if (group, name) == ("readiness", "status"):
            return {"data": {"merchant_profile": {"exists": self.ready}, "participation": {"exists": "participation_request_id" in self.state,
                                               "request_id": self.state.get("participation_request_id")},
                             "readiness": {"local_ready": self.ready, "commercial_terms_ready": self.ready,
                                           "settlement_readiness": "unknown"}}}
        if (group, name) == ("financing", "catalog"):
            return {"data": [{"plan": {"code": "pay_in_4_upfront", "id": self.plan},
                              "financing_plan_version_id": self.version, "rule": {"requestable": True},
                              "selectable_for_initial_participation": True}]}
        if (group, name) == ("participation", "admin-get"):
            return {"data": {"external_merchant_id": self.merchant, "id": self.state["participation_request_id"]}}
        if (group, name) == ("policy", "get-version"):
            return {"data": {"revision": 1}}
        if (group, name) == ("agreement", "get"):
            return {"data": {"agreement": {"document_sha256": self.doc, "template_version": 1}}}
        if (group, name) == ("terms", "approve"):
            self.ready = True
        return {"data": {}}


class OnboardingTests(unittest.TestCase):
    def setUp(self):
        self.flows = load_flows()
        self.cfg = {
            "run_id": uid(), "external_merchant_id": uid(), "external_outlet_id": uid(),
            "plan_codes": ["pay_in_4_upfront"], "commercial_terms_plan_code": "pay_in_4_upfront", "channel": "online",
            "policies": [{"family": family, "code": "flight_test", "name": "Unit test only",
                          "configuration": {}, "priority": 1, "valid_from": "2026-12-14T00:00:00Z", "reason": "unit"}
                         for family in ("checkout", "merchant_commission", "merchant_settlement")],
            "template": {"code": "unit_template", "name": "Unit only", "html_body": "<p>unit only</p>"},
            "signing_authority": {"signer_subject_id": uid(), "title": "Unit only", "valid_from": "2026-12-14T00:00:00Z",
                                  "evidence_source": "unit", "evidence_reference": "unit", "evidence_pdf_base64": "dW5pdA=="},
            "commercial_terms": {}, "commercial_reason": "unit",
        }
        self.client = MemorySession(self.flows, self.cfg["external_merchant_id"], self.cfg["external_outlet_id"])

    def test_order_and_resume_does_not_repeat_mutations(self):
        with contextlib.redirect_stdout(io.StringIO()):
            obj = Onboarding(self.client, self.flows, self.cfg, reviewed_sha=self.client.doc)
            obj.run(until="readiness", credential_output=None)
            first_mutations = [item[:2] for item in self.client.calls if
                               self.flows[item[0]].OPERATIONS[item[1]].method != "GET"]
            self.client.calls.clear()
            obj.run(until="readiness", credential_output=None)
        for earlier, later in [(("participation", "admin-submit"), ("policy", "create")),
                               (("authority", "approve"), ("agreement", "accept")),
                               (("agreement", "accept"), ("participation", "activate")),
                               (("financing", "approve"), ("terms", "propose")),
                               (("terms", "propose"), ("terms", "approve"))]:
            self.assertLess(first_mutations.index(earlier), first_mutations.index(later))
        self.assertTrue(all(self.flows[group].OPERATIONS[name].method == "GET"
                            for group, name, *_ in self.client.calls))

    def test_noninteractive_stops_before_signing_without_reviewed_sha(self):
        with contextlib.redirect_stdout(io.StringIO()), self.assertRaisesRegex(FlowError, "SHA-256"):
            Onboarding(self.client, self.flows, self.cfg).run(until="readiness", credential_output=None)
        self.assertNotIn(("agreement", "accept"), [item[:2] for item in self.client.calls])

    def test_rejects_wrong_external_merchant_before_approval(self):
        self.client.merchant = uid()
        with self.assertRaisesRegex(FlowError, "workspace"):
            Onboarding(self.client, self.flows, self.cfg, reviewed_sha=self.client.doc).run(
                until="readiness", credential_output=None,
            )
        self.assertNotIn(("participation", "approve"), [item[:2] for item in self.client.calls])


if __name__ == "__main__":
    unittest.main()
