"""Offline checks for the real-API outletless flow CLI; no provider calls."""
import argparse
import hashlib
from pathlib import Path
import tempfile
import unittest
import uuid

from point_onboarding_flow import execute, FlowError


def uid():
    return str(uuid.uuid4())


class Session:
    def __init__(self):
        self.calls = []

    def perform(self, op, **kwargs):
        self.calls.append((op, kwargs))
        return {"data": {"id": uid(), "version": 1, "payment_link_token": "fixture-token"}}


class PointOnboardingTests(unittest.TestCase):
    def args(self, **kwargs):
        return argparse.Namespace(**({key: None for key in (
            "application_id", "channel_id", "agreement_id", "template_id", "document_sha256", "reviewed_pdf",
            "point_id", "output", "token_output", "replay_key", "revision", "template_version",
            "plan_id", "plan_version_id", "merchant_id", "stage", "status", "reason", "decision",
            "limit", "before_revision", "after_id", "after_created_at", "order")}
            | kwargs))

    def test_select_and_seal_are_exact_and_outletless(self):
        session = Session()
        draft = uid()
        execute(session, "select", self.args(application_id=draft, channel_id="synthetic-channel", revision=1))
        op, call = session.calls[0]
        self.assertEqual(call["body"], {"application_id": draft, "expected_revision": 1, "sales_channel_id": "synthetic-channel"})
        self.assertTrue(op.idempotent)
        execute(session, "seal", self.args(application_id=draft, revision=2))
        self.assertNotIn("external_outlet_id", session.calls[1][1]["body"])

    def test_accept_requires_exact_reviewed_pdf(self):
        session = Session()
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "contract.pdf"
            data = b"%PDF-fixture"
            path.write_bytes(data)
            args = self.args(agreement_id=uid(), template_id=uid(), template_version=1,
                             reviewed_pdf=str(path), document_sha256="a" * 64)
            with self.assertRaises(FlowError):
                execute(session, "accept-master", args)
            self.assertEqual(session.calls, [])
            args.document_sha256 = hashlib.sha256(data).hexdigest()
            execute(session, "accept-master", args)
            body = session.calls[0][1]["body"]
            self.assertTrue(body["accepted"])
            self.assertEqual(body["document_sha256"], args.document_sha256)

    def test_publish_uses_exact_point_and_never_returns_secret(self):
        session = Session()
        point = uid()
        with self.assertRaises(FlowError):
            execute(session, "publish", self.args(point_id=point, revision=None))
        self.assertEqual(session.calls, [])
        result = execute(session, "publish", self.args(point_id=point, revision=1))
        self.assertEqual(session.calls[0][1]["body"], {"acceptance_point_id": point, "expected_activation_revision": 1})
        self.assertNotIn("financing_plan_id", session.calls[0][1]["body"])
        self.assertNotIn("financing_plan_version_id", session.calls[0][1]["body"])
        self.assertNotIn("payment_link_token", result["data"])
        self.assertTrue(session.calls[0][0].sensitive_response)

    def test_status_exact_query_and_resume_activation_revision_zero(self):
        session = Session()
        draft, point = uid(), uid()
        execute(session, "status", self.args(application_id=draft))
        self.assertEqual(session.calls[0][1]["query"], {"application_id": draft})
        execute(session, "activate-point", self.args(point_id=point, revision=0))
        self.assertEqual(session.calls[1][1]["body"], {"expected_revision": 0})

    def test_plans_and_advance_use_actual_merchant_application_routes(self):
        session = Session()
        draft, version1, version2 = uid(), uid(), uid()
        execute(session, "advance", self.args(application_id=draft))
        op, call = session.calls[0]
        self.assertEqual(op.actor, "merchant")
        self.assertIsNone(call["body"])
        self.assertEqual(call["params"], {"application_id": draft})
        with self.assertRaises(FlowError):
            execute(session, "plans", self.args(application_id=draft, plan_version_id=[version1, version1]))
        self.assertEqual(len(session.calls), 1)
        execute(session, "plans", self.args(application_id=draft, plan_version_id=[version1, version2]))
        op, call = session.calls[1]
        self.assertTrue(op.idempotent)
        self.assertEqual(call["body"], {"financing_plan_version_ids": [version1, version2]})

    def test_lifecycle_and_admin_review_preserve_actor_boundaries(self):
        session = Session()
        merchant, point, draft = uid(), uid(), uid()
        with self.assertRaises(FlowError):
            execute(session, "lifecycle", self.args(point_id=point, revision=1, status="active", reason="manual"))
        execute(session, "lifecycle", self.args(point_id=point, revision=1, status="suspended", reason="manual"))
        op, call = session.calls[0]
        self.assertEqual(op.actor, "merchant")
        self.assertNotIn("external_merchant_id", call["body"])
        execute(session, "admin-lifecycle", self.args(point_id=point, revision=2, status="pending_readiness",
                                                       reason="reviewed", merchant_id=merchant))
        op, call = session.calls[1]
        self.assertEqual(op.actor, "admin")
        self.assertEqual(call["body"]["external_merchant_id"], merchant)
        execute(session, "admin-review", self.args(application_id=draft, merchant_id=merchant, revision=1,
                                                    decision="retry", reason="reviewed"))
        self.assertEqual(session.calls[2][1]["body"], {"external_merchant_id": merchant, "expected_review_revision": 1,
                                                        "action": "retry", "reason": "reviewed"})
        execute(session, "admin-history", self.args(application_id=draft, merchant_id=merchant, before_revision=2, limit=3))
        self.assertEqual(session.calls[3][1]["query"], {"external_merchant_id": merchant, "before_revision": 2, "limit": 3})
