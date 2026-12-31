#!/usr/bin/env python3
"""Exercise rendered BNPL JWT/Lua filters with Envoy and a disposable loopback upstream."""

import argparse
import base64
import http.client
import json
import os
import socket
import subprocess
import sys
import tempfile
import threading
import time
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

import yaml

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from lib.env_config import EnvConfigError, load_suite_env  # noqa: E402

GATEWAY = Path(__file__).resolve().parents[3] / "deploy/gateway"
CONFIGS = ("local/envoy/envoy.yaml", "hamravesh/envoy/envoy.yaml")
IMAGE = "docker.arvancloud.ir/envoyproxy/envoy:v1.40.2"
ISSUER = "https://fixture.invalid/issuer"
AUDIENCE = "fixture-validation-audience"
PROOF = "fixture-validation-proof"
SIGNUP_PROOF = "fixture+signup/proof="
SUBJECT = "8b000001-0000-4000-8000-000000000001"
PERMISSION = "bnpl:checkoutsessions:start:self"
PATH = "/api/v1/payment-links/mpl_synthetic/checkout-sessions"
REGISTRATION_PATH = "/api/v1/merchant-onboarding/phone-challenges"
REGISTRATION_UPSTREAM = "/merchants/onboarding/phone-challenges"
TEST_COOKIE = "registration_fixture=synthetic; Path=/; Secure; HttpOnly"
APPLICATIONS = "/api/v1/merchant-onboarding/applications"
APPLICATIONS_UPSTREAM = "/merchants/onboarding/applications"
HISTORY_COOKIE = "__Secure-registration_history=synthetic"
CASE_COOKIE = "__Secure-registration_case=synthetic; Path=/; Secure; HttpOnly"
APPLICATION_ID = "8b000002-0000-4000-8000-000000000002"
CASE_SESSION = CASE_COOKIE.split(";", 1)[0]
POSTAL_SUFFIX = "/postal-address-suggestions"


class Capture(BaseHTTPRequestHandler):
    def do_GET(self):
        self.server.requests.append((self.path, self.headers, b""))
        if self.path.startswith(APPLICATIONS_UPSTREAM + "?"):
            if self.headers.get("Cookie") == HISTORY_COOKIE:
                self.history_response(200, b'{"data":{"items":[]}}')
            else:
                self.history_response(401, b'{"code":"registration.unauthorized"}')
            return
        self.send_response(404)
        self.end_headers()

    def history_response(self, status, body, cookie=None):
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        # Verify the Gateway replaces an upstream cache directive.
        self.send_header("Cache-Control", "public, max-age=60")
        if cookie is not None:
            self.send_header("Set-Cookie", cookie)
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", "0")))
        self.server.requests.append((self.path, self.headers, body))
        if self.path == REGISTRATION_UPSTREAM:
            self.send_response(400)
            self.send_header("Content-Type", "application/json")
            self.send_header("Set-Cookie", TEST_COOKIE)
            self.end_headers()
            self.wfile.write(b'{"code":"registration.invalid_request"}')
            return

        if self.path == f"{APPLICATIONS_UPSTREAM}/{APPLICATION_ID}/resume":
            self.history_response(200, b'{"data":{"resumed":true}}', CASE_COOKIE)
            return

        if self.path == f"{APPLICATIONS_UPSTREAM}/{APPLICATION_ID}{POSTAL_SUFFIX}":
            if self.headers.get("Cookie") == CASE_SESSION:
                self.history_response(200, b'{"data":{"suggestions":[]}}')
            else:
                self.history_response(401, b'{"code":"registration.session_required"}')
            return

        self.send_response(204)
        self.end_headers()

    def log_message(self, *_args):
        pass

def output(*args, data=None):
    return subprocess.check_output(args, input=data, stderr=subprocess.PIPE)

def b64(data):
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode()

def token_fixture(key):
    output("openssl", "genpkey", "-algorithm", "RSA", "-pkeyopt", "rsa_keygen_bits:2048",
           "-pkeyopt", "rsa_keygen_pubexp:65537", "-out", str(key))
    modulus = output("openssl", "rsa", "-in", str(key), "-noout", "-modulus")
    keyset = {"keys": [{"kty": "RSA", "kid": "smoke", "alg": "RS256",
                       "n": b64(bytes.fromhex(modulus.decode().strip().split("=", 1)[1])), "e": "AQAB"}]}
    claims = {"iss": ISSUER, "aud": AUDIENCE, "sub": SUBJECT, "typ": "access",
              "sid": str(uuid.uuid4()), "tenant_id": str(uuid.uuid4()), "context_id": str(uuid.uuid4()),
              "permissions": [PERMISSION], "exp": int(time.time()) + 300}
    chunks = [b64(json.dumps(part).encode()) for part in [{"alg": "RS256", "kid": "smoke"}, claims]]
    signature = output("openssl", "dgst", "-sha256", "-sign", str(key), data=".".join(chunks).encode())
    return keyset, ".".join(chunks + [b64(signature)])

def local_config(source, keyset, port, upstream):
    rendered = source.read_text(encoding="utf-8")
    for marker, value in {
        "__DPAY_JWT_ISSUER__": ISSUER,
        "__DPAY_JWT_AUDIENCE__": AUDIENCE,
        "__DPAY_GATEWAY_TRUST_PROOF__": PROOF,
        "__REQUIRED_PAYMENT_LINK_RESOLVE_PROXY_PROOF__": "fixture-link-proof",
        "__REQUIRED_MERCHANT_SIGNUP_PROXY_PROOF__": SIGNUP_PROOF,
    }.items():
        rendered = rendered.replace(marker, value)
    parsed = yaml.safe_load(rendered)
    resources = parsed["static_resources"]
    # Preserve the public route table, JWT matching, and Lua. Only transport
    # and upstream endpoints are replaced; the private OIDC listener is not run.
    listeners = [listener for listener in resources["listeners"]
                 if any(f["name"] == "envoy.filters.http.jwt_authn"
                        for chain in listener["filter_chains"]
                        for network in chain["filters"]
                        for f in network["typed_config"].get("http_filters", []))]
    assert len(listeners) == 1
    listener = listeners[0]
    listener["address"] = {"socket_address": {"address": "127.0.0.1", "port_value": port}}
    listener.pop("additional_addresses", None)
    for chain in listener["filter_chains"]:
        chain.pop("transport_socket", None)
        for network in chain["filters"]:
            for f in network["typed_config"]["http_filters"]:
                if f["name"] == "envoy.filters.http.jwt_authn":
                    for provider in f["typed_config"]["providers"].values():
                        del provider["remote_jwks"]
                        provider["local_jwks"] = {"inline_string": json.dumps(keyset)}
    clusters = []
    for cluster in resources["clusters"]:
        name = cluster["name"]
        fixture = {"name": name, "type": "STATIC", "connect_timeout": "1s"}
        if name in ("bnpl_backend", "merchant_service"):
            fixture["load_assignment"] = {
                "cluster_name": name,
                "endpoints": [{"lb_endpoints": [{"endpoint": {"address": {"socket_address": {
                    "address": "127.0.0.1", "port_value": upstream,
                }}}}]}],
            }
        clusters.append(fixture)
    return {"static_resources": {"listeners": listeners, "clusters": clusters}}

def request(port, token=None, *, spoof=False):
    headers = {"Host": "api.bnpl.test", "Content-Type": "application/json",
               "Idempotency-Key": "synthetic-smoke"}
    if spoof:
        headers.update({"X-Auth-Subject-Id": "spoofed-subject",
                        "X-Auth-Mobile-Number": "spoofed-mobile"})
    if token is not None:
        headers["Authorization"] = "Bearer " + token
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=1)
    try:
        conn.request("POST", PATH, '{"requested_amount_minor":10000,"currency":"IRR"}', headers)
        response = conn.getresponse()
        response.read()
        return response.status
    finally:
        conn.close()

def registration_preflight(port, origin):
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=1)
    try:
        conn.request("OPTIONS", REGISTRATION_PATH, headers={
            "Host": "api.bnpl.test",
            "Origin": origin,
            "Access-Control-Request-Method": "POST",
            "Access-Control-Request-Headers": "content-type,idempotency-key",
        })
        response = conn.getresponse()
        response.read()
        return response.status, response.getheader("Access-Control-Allow-Origin")
    finally:
        conn.close()

def check_registration_cors(port, source):
    env = source.relative_to(GATEWAY).parts[0]
    primary_origins = {
        "hamravesh": "https://dlend.ir",
        "local": "https://frontend.bnpl.test:5173",
    }
    allowed = (primary_origins[env], "http://localhost:3000")
    denied = ("http://localhost:3001", "https://unrelated.invalid") + tuple(
        origin for other_env, origin in primary_origins.items() if other_env != env
    )
    for origin in allowed:
        assert registration_preflight(port, origin) == (200, origin), origin
    for origin in denied:
        assert registration_preflight(port, origin)[1] is None, origin

def check_registration_forwarding(port, upstream, expected_proof):
    origin = "http://localhost:3000"
    for spoof in (False, True):
        key = str(uuid.uuid4())
        conn = http.client.HTTPConnection("127.0.0.1", port, timeout=1)
        try:
            conn.putrequest("POST", REGISTRATION_PATH, skip_host=True)
            conn.putheader("Host", "api.bnpl.test")
            conn.putheader("Content-Type", "application/json")
            conn.putheader("Content-Length", "2")
            conn.putheader("Idempotency-Key", key)
            conn.putheader("Origin", origin)
            conn.putheader("Cookie", "registration_fixture=synthetic")
            if spoof:
                for header in ("Authorization", "X-Applicant-Credential", "X-Auth-Subject-Id",
                               "X-Auth-Unrecognized", "X-Internal-Auth-Gateway-Proof", "X-Internal-Unrecognized",
                               "X-Internal-Signup-Proxy-Proof", "X-Internal-Signup-Client-IP"):
                    conn.putheader(header, "untrusted")
                conn.putheader("x-internal-signup-proxy-proof", "second-untrusted")
                conn.putheader("x-internal-signup-client-ip", "203.0.113.10")
                conn.putheader("X-Forwarded-For", "203.0.113.10")
            conn.endheaders(b"{}")
            response = conn.getresponse()
            assert response.status == 400, response.status
            assert response.getheader("Access-Control-Allow-Origin") == origin
            assert response.getheader("Set-Cookie") == TEST_COOKIE
            assert json.loads(response.read())["code"] == "registration.invalid_request"
        finally:
            conn.close()

        assert len(upstream.requests) == 1
        path, headers, body = upstream.requests.pop()
        assert path == REGISTRATION_UPSTREAM
        assert body == b"{}"
        assert headers.get_all("x-internal-signup-proxy-proof") == [expected_proof]
        assert headers.get_all("x-internal-signup-client-ip") == ["127.0.0.1"]
        assert {name.lower() for name in headers if name.lower().startswith(("x-auth-", "x-internal-"))} == {
            "x-internal-signup-proxy-proof", "x-internal-signup-client-ip",
        }
        assert "Authorization" not in headers
        assert "X-Applicant-Credential" not in headers
        assert headers["Content-Type"] == "application/json"
        assert headers["Idempotency-Key"] == key
        assert headers["Origin"] == origin
        assert headers["Cookie"] == "registration_fixture=synthetic"

def check_application_history(port, upstream, expected_proof):
    origin = "http://localhost:3000"
    base_headers = {"Host": "api.bnpl.test", "Origin": origin}
    suffix = "?after=one%2Btwo&page_size=15"
    resume = f"{APPLICATIONS}/{APPLICATION_ID}/resume"
    key = str(uuid.uuid4())

    def call(method, path, headers, body=None):
        conn = http.client.HTTPConnection("127.0.0.1", port, timeout=2)
        try:
            conn.request(method, path, body=body, headers={**base_headers, **headers})
            response = conn.getresponse()
            return response.status, response.headers, response.read()
        finally:
            conn.close()

    def assert_forwarded(path, cookie, body, request_key=None):
        assert len(upstream.requests) == 1
        actual, headers, captured = upstream.requests.pop()
        assert actual == path
        assert captured == body
        assert headers.get("Cookie") == cookie
        assert headers.get("Idempotency-Key") == request_key
        assert headers.get_all("x-internal-signup-proxy-proof") == [expected_proof]
        assert headers.get_all("x-internal-signup-client-ip") == ["127.0.0.1"]
        assert "Authorization" not in headers

    status, headers, body = call("GET", APPLICATIONS + suffix, {"Cookie": HISTORY_COOKIE})
    assert status == 200 and json.loads(body) == {"data": {"items": []}}, (status, body)
    assert headers.get_all("Cache-Control") == ["no-store"]
    assert headers.get("Access-Control-Allow-Origin") == origin
    assert headers.get("Access-Control-Allow-Credentials") == "true"
    assert_forwarded(APPLICATIONS_UPSTREAM + suffix, HISTORY_COOKIE, b"")

    status, headers, body = call("GET", APPLICATIONS + suffix, {})
    assert status == 401 and json.loads(body).get("code") == "registration.unauthorized", (status, body)
    assert headers.get_all("Cache-Control") == ["no-store"]
    assert_forwarded(APPLICATIONS_UPSTREAM + suffix, None, b"")

    status, headers, _ = call("OPTIONS", resume, {
        "Access-Control-Request-Method": "POST",
        "Access-Control-Request-Headers": "content-type,idempotency-key",
    })
    assert status == 200 and headers.get("Access-Control-Allow-Origin") == origin
    assert not upstream.requests

    status, headers, body = call("POST", resume, {
        "Cookie": HISTORY_COOKIE, "Content-Type": "application/json", "Idempotency-Key": key,
    }, "{}")
    assert status == 200 and json.loads(body) == {"data": {"resumed": True}}, (status, body)
    assert headers.get_all("Set-Cookie") == [CASE_COOKIE]
    assert headers.get_all("Cache-Control") == ["no-store"]
    assert headers.get("Access-Control-Allow-Credentials") == "true"
    assert_forwarded(f"{APPLICATIONS_UPSTREAM}/{APPLICATION_ID}/resume", HISTORY_COOKIE, b"{}", key)

    postal = f"{APPLICATIONS}/{APPLICATION_ID}{POSTAL_SUFFIX}"
    postal_upstream = f"{APPLICATIONS_UPSTREAM}/{APPLICATION_ID}{POSTAL_SUFFIX}"
    status, headers, _ = call("OPTIONS", postal, {
        "Access-Control-Request-Method": "POST",
        "Access-Control-Request-Headers": "content-type,idempotency-key",
    })
    assert status == 200 and headers.get("Access-Control-Allow-Origin") == origin
    assert not upstream.requests

    postal_headers = {"Content-Type": "application/json", "Idempotency-Key": str(uuid.uuid4())}
    status, headers, body = call("POST", postal, postal_headers, "{}")
    assert status == 401 and json.loads(body).get("code") == "registration.session_required", (status, body)
    assert headers.get_all("Cache-Control") == ["no-store"]
    assert_forwarded(postal_upstream, None, b"{}", postal_headers["Idempotency-Key"])

    postal_headers["Idempotency-Key"] = str(uuid.uuid4())
    status, headers, body = call("POST", postal, {**postal_headers, "Cookie": CASE_SESSION}, "{}")
    assert status == 200 and json.loads(body) == {"data": {"suggestions": []}}, (status, body)
    assert headers.get("Access-Control-Allow-Credentials") == "true"
    assert_forwarded(postal_upstream, CASE_SESSION, b"{}", postal_headers["Idempotency-Key"])

    for method, path in (
        ("GET", resume), ("PUT", APPLICATIONS), ("POST", resume + "/other"),
        ("GET", postal), ("PUT", postal), ("POST", postal + "/other"),
    ):
        status, _, _ = call(method, path, {})
        assert status == 401, (method, path, status)
    assert not upstream.requests


def check_bnpl_route_coverage(port, upstream, jwt, env):
    api_host = "api.bnpl.test" if env == "local" else "api.dev.dlend.ir"
    short_host = "dpay.ir:8443" if env == "local" else "dev.dlend.ir"
    origin = "https://frontend.bnpl.test:5173" if env == "local" else "https://dlend.ir"

    def send(method, path, host=api_host, headers=None):
        conn = http.client.HTTPConnection("127.0.0.1", port, timeout=2)
        try:
            h = {"Host": host, **(headers or {})}
            conn.request(method, path, "{}" if method == "POST" else None, h)
            response = conn.getresponse()
            response.read()
            return response.status, response.getheader("Access-Control-Allow-Origin")
        finally:
            conn.close()

    # The fixture records forwarding, not application authorization. A
    # synthetic JWT must reach BNPL; only BNPL evaluates endpoint permissions.
    for method, path in (
        ("POST", "/api/v1/admin/business-partners/id/memberships/id/request-termination"),
        ("GET", "/api/v1/admin/credits/allocation/defaults"),
        ("POST", "/api/v1/admin/financing-plans/id/versions/id/publish"),
        ("GET", "/api/v1/admin/contracts/id/merchant-settlement-plan"),
        ("POST", "/api/v1/admin/merchant/onboarding/acceptance-points/bind"),
        ("GET", "/api/v1/business-partners/id/obligations"),
    ):
        assert send(method, path)[0] == 401, path
        assert send(method, path, headers={"Authorization": "Bearer invalid.jwt.signature"})[0] == 401, path
        assert not upstream.requests, path
        assert send("OPTIONS", path, headers={
            "Origin": origin, "Access-Control-Request-Method": method,
            "Access-Control-Request-Headers": "authorization,content-type",
        }) == (200, origin), path
        assert not upstream.requests, path
        assert send(method, path, headers={"Authorization": "Bearer " + jwt})[0] == (204 if method == "POST" else 404), path
        observed_path, headers, _ = upstream.requests.pop()
        assert observed_path == path, path
        assert headers.get("X-Auth-Subject-Id") == SUBJECT, path
        assert headers.get("X-Auth-Permissions") == PERMISSION, path
        assert not upstream.requests, path

    assert send("GET", "/s/opaque_A-1", short_host)[0] == 404
    observed_path, headers, _ = upstream.requests.pop()
    assert observed_path == "/s/opaque_A-1"
    assert headers.get("Host") == short_host
    for method, path, host in (
        ("GET", "/s/opaque_A-1", api_host),
        ("GET", "/opaque_A-1", short_host),
        ("GET", "/s/opaque_A-1/extra", short_host),
        ("POST", "/s/opaque_A-1", short_host),
        ("GET", "/api/v1/admin/credits/allocation/defaults", short_host),
        ("POST", "/api/v1/admin/business-partners/id/memberships/id/unknown", api_host),
    ):
        send(method, path, host, {"Authorization": "Bearer " + jwt})
        assert not upstream.requests, (method, path, host)
    if env == "hamravesh":
        assert send("GET", "/s/opaque_A-1", "s.dev.dlend.ir")[0] == 404
        assert not upstream.requests


def smoke(source, keyset, jwt, directory, upstream):
    with socket.socket() as reserve:
        reserve.bind(("127.0.0.1", 0))
        port = reserve.getsockname()[1]
    fixture = directory / "envoy.yaml"
    fixture.write_text(yaml.safe_dump(local_config(source, keyset, port, upstream.server_port)))
    name = "bnpl-envoy-subject-" + uuid.uuid4().hex[:12]
    # Host networking connects only the two loopback fixture endpoints.
    try:
        started = subprocess.run(
            ["docker", "run", "--detach", "--rm", "--pull", "never", "--network", "host", "--name", name,
             "-v", f"{fixture}:/fixture.yaml:ro", "--entrypoint", "envoy", IMAGE,
             "--disable-hot-restart", "--concurrency", "1", "--log-level", "error", "-c", "/fixture.yaml"],
            capture_output=True, text=True, timeout=60, check=False,
        )
        if started.returncode:
            raise RuntimeError(f"Envoy failed to start for {source.relative_to(GATEWAY)}: {started.stderr}")
        deadline = time.monotonic() + 60
        while time.monotonic() < deadline:
            try:
                denied = request(port)
            except (OSError, http.client.HTTPException):
                time.sleep(0.1)
                continue
            break
        else:
            logs = subprocess.run(["docker", "logs", name], capture_output=True,
                                  text=True, timeout=15, check=False)
            raise RuntimeError(f"Envoy did not become ready for {source.relative_to(GATEWAY)}: {logs.stderr}")
        assert denied == 401, denied
        assert request(port, "invalid.jwt.signature") == 401
        check_registration_cors(port, source)
        assert not upstream.requests
        env = source.relative_to(GATEWAY).parts[0]
        expected_proof = SIGNUP_PROOF if env == "local" else PROOF
        check_registration_forwarding(port, upstream, expected_proof)
        check_application_history(port, upstream, expected_proof)
        for spoof in (False, True):
            assert request(port, jwt, spoof=spoof) == 204
            assert len(upstream.requests) == 1
            path, raw_headers, _ = upstream.requests.pop()
            headers = {k.lower(): v for k, v in raw_headers.items()}
            assert path == PATH
            assert headers.get("x-auth-subject-id") == SUBJECT
            assert headers.get("x-auth-permissions") == PERMISSION
            assert headers.get("x-internal-auth-gateway-proof") == PROOF
            assert "x-auth-mobile-number" not in headers
            assert "authorization" not in headers
            assert headers.get("idempotency-key") == "synthetic-smoke"
        check_bnpl_route_coverage(port, upstream, jwt, env)
        print(f"PASS {source.relative_to(GATEWAY)}: BNPL route coverage fixture; JWT without mobile forwarded; spoofed headers stripped; no/invalid JWT denied; Merchant registration, history and postal suggestion routing, CORS, cookies and trusted upstream headers verified")
    finally:
        subprocess.run(["docker", "rm", "-f", name], check=False,
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=30)

def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--env-file", help="load an alternate Gateway suite configuration file")
    try:
        parser.parse_args(load_suite_env(__file__, argv))
    except EnvConfigError as error:
        parser.error(str(error))

    if not __debug__:
        raise RuntimeError("The gateway smoke test needs Python assertions enabled")
    endpoint = os.environ.get("DOCKER_HOST") or os.environ.get("INTEGRATION_GATEWAY_DOCKER_SOCKET") or output(
        "docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}",
    ).decode().strip()
    if not endpoint.startswith("unix://"):
        raise RuntimeError("The test requires a local Docker socket")
    os.environ["DOCKER_HOST"] = endpoint
    with tempfile.TemporaryDirectory(prefix="bnpl-envoy-subject-") as tmp, \
            ThreadingHTTPServer(("127.0.0.1", 0), Capture) as server:
        directory = Path(tmp)
        keyset, jwt = token_fixture(directory / "fixture.key")
        server.requests = []
        thread = threading.Thread(target=server.serve_forever)
        thread.start()
        try:
            for name in CONFIGS:
                smoke(GATEWAY / name, keyset, jwt, directory, server)
        finally:
            server.shutdown()
            thread.join()

if __name__ == "__main__":
    main()
