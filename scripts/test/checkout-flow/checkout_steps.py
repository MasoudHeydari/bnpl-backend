"""Operations shared by the hosted, Payment Link and negative checkout runners."""

from __future__ import annotations

import re
import time
from typing import Any
from urllib.parse import quote, urlsplit
from uuid import UUID, uuid4

PARTNER = "/api/v1/partner/checkout-sessions"
HOSTED = "/api/v1/checkout-sessions/"
LINKS = "/api/v1/payment/links"
KINDS = ("pay_in_installments", "pay_next_month")
FINAL = {"completed", "verify_pending", "canceled", "expired", "unavailable"}
SAFE_OUTCOMES = ("success", "failure", "cancel", "expire")

class CheckoutError(ValueError):
    """A sanitized expectation or input error."""

def envelope(response: dict[str, Any]) -> dict[str, Any]:
    value = response.get("data")
    if not isinstance(value, dict):
        raise CheckoutError("response missing data object")
    return value

def session(value: Any) -> str:
    if not isinstance(value, str) or not re.fullmatch(r"cs_[0-9a-f]{64}", value):
        raise CheckoutError("invalid or absent checkout session token")
    return value

def segment(value: str) -> str:
    if not value or value in {".", ".."} or not re.fullmatch(r"[A-Za-z0-9_-]+", value):
        raise CheckoutError("invalid path identifier")
    return quote(value, safe="")

def gen(response: dict[str, Any]) -> int:
    value = response.get("evaluation_generation")
    if type(value) is not int or value < 1:
        raise CheckoutError("response missing a valid evaluation generation")
    return value

def call(client: Any, method: str, path: str, body: dict[str, Any] | None = None,
         headers: dict[str, str] | None = None, statuses: tuple[int, ...] = (200,),
         *, sensitive_response: bool = False, actor: str | None = None) -> dict[str, Any]:
    _, response = client.request(method, path, body=body, headers=headers, statuses=statuses, actor=actor,
                                 sensitive_response=sensitive_response)
    return response

def data(client: Any, method: str, path: str, body: dict[str, Any] | None = None,
         headers: dict[str, str] | None = None, statuses: tuple[int, ...] = (200,),
         *, actor: str | None = None) -> dict[str, Any]:
    return envelope(call(client, method, path, body, headers, statuses, actor=actor))

def create(client: Any, headers: dict[str, str], body: dict[str, Any]) -> dict[str, Any]:
    result = data(client, "POST", PARTNER, body, headers, (200, 201))
    session(result.get("checkout_session_id"))
    return result

def choose(client: Any, path: str, kind: str, evaluation_generation: int,
           headers: dict[str, str] | None = None, *, actor: str | None = None) -> dict[str, Any]:
    if kind not in KINDS:
        raise CheckoutError("unsupported credit kind")
    return data(client, "PUT", path + "/selection",
                {"credit_kind": kind, "expected_evaluation_generation": evaluation_generation}, headers, actor=actor)

def approved(response: dict[str, Any]) -> None:
    if not isinstance(response.get("offer"), dict) or response["offer"].get("outcome") != "approved":
        raise CheckoutError("credit selection not approved; inspect the sanitized offer")

def issue_otp(client: Any, path: str, generation: int) -> None:
    issued = data(client, "POST", path + "/otp", {"evaluation_generation": generation})
    if issued.get("otp_sent") is not True and issued.get("otp_availability") != "awaiting_entry":
        raise CheckoutError("OTP issuance did not produce an available code")

def confirm(client: Any, path: str, generation: int, *, otp: str | None = None,
            headers: dict[str, str] | None = None, actor: str | None = None,
            command_key: str | None = None, retry_payment_token: str | None = None) -> dict[str, Any]:
    body: dict[str, Any] = {"evaluation_generation": generation}
    if otp is not None:
        if not re.fullmatch(r"[0-9]{6}", otp):
            raise CheckoutError("OTP must contain six digits")
        body["otp"] = otp
    if retry_payment_token is not None:
        body["retry_payment_token"] = str(UUID(retry_payment_token))
    command_headers = dict(headers or {})
    command_headers["Idempotency-Key"] = command_key or command_headers.get("Idempotency-Key") or str(uuid4())
    return data(client, "POST", path + "/confirm", body, command_headers, actor=actor)

def read_dev_otp(control: Any, token: str, recipient: str, template: str) -> str:
    response = call(control, "POST", "/control/otp",
                    {"recipient": recipient, "template_id": template}, {"Authorization": "Bearer " + token},
                    sensitive_response=True)
    code = response.get("otp")
    if not isinstance(code, str) or not re.fullmatch(r"[0-9]{6}", code):
        raise CheckoutError("Development Control returned no valid OTP")
    return code

def origin(value: str) -> tuple[str, str | None, int | None]:
    try:
        parts = urlsplit(value)
        port = parts.port or (443 if parts.scheme == "https" else 80)
    except ValueError:
        raise CheckoutError("invalid URL port") from None
    if parts.username is not None or parts.password is not None:
        raise CheckoutError("URLs cannot contain credentials")
    return parts.scheme, parts.hostname, port

def fake_session(control_base: str, redirect: str) -> str:
    if origin(redirect) != origin(control_base):
        raise CheckoutError("redirect does not belong to the configured Development Control origin")
    url = urlsplit(redirect)
    match = re.fullmatch(r"/fake-payment/([a-fA-F0-9-]{36})", url.path)
    if not match or url.query or url.fragment:
        raise CheckoutError("not an issued Fake Provider payment redirect")
    try:
        return str(UUID(match[1]))
    except ValueError:
        raise CheckoutError("invalid Fake Provider session identifier") from None

def publish_payment(control: Any, control_base: str, token: str, redirect: str, outcome: str) -> None:
    if outcome not in SAFE_OUTCOMES:
        raise CheckoutError("unsupported Fake Provider outcome")
    payment_id = fake_session(control_base, redirect)
    result = call(control, "POST", "/control/payments/" + payment_id,
                  {"outcome": outcome}, {"Authorization": "Bearer " + token}, (202,))
    if result.get("published") is not True:
        raise CheckoutError("Development Control did not acknowledge publication")

def poll(reader: Any, *, attempts: int, delay: float, sleep: Any = time.sleep) -> dict[str, Any]:
    if not 1 <= attempts <= 120 or not 0.1 <= delay <= 10:
        raise CheckoutError("poll attempts must be 1–120 and interval 0.1–10 seconds")
    for attempt in range(attempts):
        result = reader()
        if result.get("status") in FINAL or result.get("confirmation_status") in {
            "retry_available", "needs_attention", "reconfirm_required"
        }:
            return result
        if attempt < attempts - 1:
            retry = result.get("retry_after_seconds")
            sleep(max(delay, min(float(retry), 10)) if type(retry) is int and retry > 0 else delay)
    raise CheckoutError("polling ended before BNPL reported a final or actionable state")

def verify(client: Any, headers: dict[str, str], token: str, order: str) -> dict[str, Any]:
    result = data(client, "POST", PARTNER + "/" + session(token) + "/verify",
                  {"merchant_order_id": order}, headers)
    if result.get("status") != "completed" or result.get("merchant_order_id") != order:
        raise CheckoutError("merchant verification did not establish completed status for this order")
    return result
