# Phase 5 delivery — Checkout Session, selection & financing-plan freeze

**Status:** Phase 5 **COMPLETE**. Do **not** start Phase 6 without an explicit
instruction.

Persian summary: [`phase-5-checkout.fa.md`](phase-5-checkout.fa.md).

Architecture: [`../architecture/checkout-architecture.md`](../architecture/checkout-architecture.md)
(FA: [`checkout-architecture.fa.md`](../architecture/checkout-architecture.fa.md)).

Audit (locked Q&A + closed gaps):
[`../architecture/checkout-phase5-audit.md`](../architecture/checkout-phase5-audit.md).

Partner contract:
[`../integration/partner-checkout.en.md`](../integration/partner-checkout.en.md).

Frontend Hosted guide:
[`../frontend/bnpl-frontend.en.md`](../frontend/bnpl-frontend.en.md).

## Locked decisions

| # | Topic | Locked |
| --- | --- | --- |
| Q1 | Several FinancingPlans for one CreditKind | **C** — ordered `financing_plan_codes`; first ACTIVE + merchant/channel/amount fit |
| Q2 | Merchant gate source of truth | **yes** — Phase 3 plan + channel eligibilities; delete legacy credit-kind toggle |
| Q3 | Customer auth online/POS | **B** — phone + checkout OTP; normal login only for `payment_link` (Phase 6) |
| Q4 | Trusted channel + POS | **A** — `merchant_terminals.channel`; POS via Checkout Session + `external_pos_gps_id` |

## What was implemented

- Partner Checkout Session for **online and POS** with terminal-derived
  `purchase_channel`.
- Partner `PUT .../credit-kind` = **preferred** kind only (no Offer, no generation bump).
- Hosted `GET` `credit_options[]` with remaining/spendable/`purchase_allowed`.
- Hosted `PUT .../selection` → resolve checkout policy + ordered financing plans
  + Phase 3 gates + cooperation agreement → Decision/Offer freeze.
- Confirm revalidates frozen plan/channel/agreement (`RevalidateCheckoutOffer`).
- Origination customer fee, merchant commission, and settlement use **frozen**
  `financing_plan_code` (count-derived identity removed from origination).
- OTP retained for online/POS; Hosted `POST .../start` removed.
- Schema: session preference/selection/channel, allocation plan freeze fields,
  contract channel/plan/kind denorm, terminal channel, `payment_link` in CHECKs
  for plumbing only.

## Schema / API changes (summary)

**Keep / change**

- `POST /api/v1/partner/checkout-sessions` — channel from terminal; no Offer in response.
- `PUT /api/v1/partner/checkout-sessions/{checkout_session_id}/credit-kind` — preference only.
- Hosted `GET /api/v1/checkout-sessions/{token}` — `credit_options`, preference/default/selected.
- Hosted `PUT /api/v1/checkout-sessions/{token}/selection` — **new**.
- Hosted `POST .../otp-challenges`, `.../confirm`, confirmation-status, return, cancel — retained.

**Delete**

- `POST /api/v1/checkout-sessions/{token}/start`
- `POST /api/v1/checkout-decisions` and `POST /api/v1/checkout-decisions/{id}/contracts`
- Admin `GET|PUT /api/v1/admin/merchants/{id}/credit-kinds…`
- `OfferPreparationMode` model/API/events and legacy merchant credit-kind toggle

## Deleted obsolete paths

- Pre-selection Offer building (`on_create` / `on_start` / START).
- Direct authenticated POS decision → contract create HTTP routes.
- `FinancingPlanCodeForInstallmentCount` at origination.
- Hard-coded merchant “only pay-in-4 requestable” catalog gate (replaced by
  Phase 3 eligibilities / admin plan flags).

## Test results

Per delivery instruction / observed `make test-all` **PASS**:

| Suite | Result |
| --- | --- |
| Unit (`make test`) | **3200** passed |
| Integration (`make test-integration`) | **3396** passed |
| Combined | **`make test-all` PASS** |

Race smoke (delivery verification) — **PASS**:

```bash
go test -race -tags development \
  ./pkg/core/usecase/checkoutsessionuc/ \
  ./pkg/core/usecase/merchantsettlementuc/
```

```text
ok  checkoutsessionuc     1.564s
ok  merchantsettlementuc  1.030s
```

## Explicitly out of scope — Phase 6 NOT started

- **`payment_link` issuance** (channel enum plumbing only).
- Normal Identity login Hosted path for payment-link channel.
- Any Phase 6 payment-link product / FC issuance work.

## Commit note

Primary Phase 5 implementation is on **`9ce79f5e`** (“Phase 5”). Delivery
docs, frontend/partner doc sync, and a few integration-fixture/settler
checksum follow-ups may still be **uncommitted** on the working tree — verify
`git status` before tagging a release.
Do **not** commit secrets (e.g. `.env.hamravesh`; gitignored via `.env.*`).

## Related follow-ups (non-blocking)

- Residual customer-list wire `repayment_plan` → `financing_plan` cleanup where
  still present outside Hosted/Partner checkout surfaces.
- Optional earlier commission-quote pin at Confirm (audit §7 recommendation).
