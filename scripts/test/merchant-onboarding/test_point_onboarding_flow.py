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
        return {"data": {"id": uid(), "version": 1, "public_token": "fixture-token"}}


class PointOnboardingTests(unittest.TestCase):
    def args(self, **kwargs):
        return argparse.Namespace(**({key: None for key in (
            "draft_id", "channel_id", "agreement_id", "template_id", "document_sha256", "reviewed_pdf",
            "point_id", "output", "token_output", "replay_key", "revision", "template_version")}
            | kwargs))

    def test_select_and_seal_are_exact_and_outletless(self):
        session = Session()
        draft = uid()
        execute(session, "select", self.args(draft_id=draft, channel_id="synthetic-channel", revision=1))
        op, call = session.calls[0]
        self.assertEqual(call["body"], {"draft_id": draft, "expected_revision": 1, "sales_channel_id": "synthetic-channel"})
        self.assertTrue(op.idempotent)
        execute(session, "seal", self.args(draft_id=draft, revision=2))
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
        result = execute(session, "publish", self.args(point_id=point, revision=1))
        self.assertEqual(session.calls[0][1]["body"], {"point_id": point, "expected_activation_revision": 1})
        self.assertNotIn("public_token", result["data"])
        self.assertTrue(session.calls[0][0].sensitive_response)

    def test_status_exact_query_and_resume_activation_revision_zero(self):
        session = Session()
        draft, point = uid(), uid()
        execute(session, "status", self.args(draft_id=draft))
        self.assertEqual(session.calls[0][1]["query"], {"draft_id": draft})
        execute(session, "activate-point", self.args(point_id=point, revision=0))
        self.assertEqual(session.calls[1][1]["body"], {"expected_revision": 0})
