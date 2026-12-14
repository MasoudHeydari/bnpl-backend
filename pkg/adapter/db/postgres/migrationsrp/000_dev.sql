-- ============================================================
-- 1. merchant_profiles (2 records)
-- ============================================================
INSERT INTO bnpl.merchant_profiles (id, external_merchant_id, display_name, status, funding_models, settlement_models, currencies, risk_tier, max_amount_minor, currency, max_tenure_months, jurisdiction, created_at, updated_at)
VALUES
    ('dc520782-b4a1-4c3e-840a-8ce04f7bfacb', '1e7c3dd4-0e8b-4ec1-aede-2a119f3ffecc', 'Damz', 'active', '["platform_funded"]', '["direct"]', '["IRR"]', 'low', 2000000000, 'IRR', 4, 'IR', '2026-07-04 16:00:28.257+00', '2026-07-04 16:00:28.973+00'),
    ('2813b97e-086f-47d2-b9c0-48d74e32a9c7', '27afba8d-9fa8-400d-853a-fdf35619ad3a', 'DMart', 'active', '["platform_funded"]', '["direct"]', '["IRR"]', 'low', 1000000000, 'IRR', 4, 'IR', '2026-07-04 16:00:28.257+00', '2026-07-04 16:00:28.973+00');

-- ============================================================
-- 2. merchant_outlets (4 records)
-- ============================================================
-- Two PHYSICAL outlets plus one VIRTUAL outlet for Damz, and one VIRTUAL outlet for DMart.
INSERT INTO bnpl.merchant_outlets (id, merchant_profile_id, external_merchant_id, external_outlet_id, status, presences, jurisdiction, created_at, updated_at)
VALUES
    ('7c256ca9-c12e-480b-881f-76fa7c607b60', 'dc520782-b4a1-4c3e-840a-8ce04f7bfacb', '1e7c3dd4-0e8b-4ec1-aede-2a119f3ffecc', 'f316f4d5-a614-4a54-bf1d-4441e5c9a98b', 'active', '["PHYSICAL"]', 'IR', '2026-07-04 12:35:28.031501+00', '2026-07-04 12:35:28.031501+00'),
    ('1c3d02e9-31d7-44d7-8bac-7da32a31544d', 'dc520782-b4a1-4c3e-840a-8ce04f7bfacb', '1e7c3dd4-0e8b-4ec1-aede-2a119f3ffecc', 'faae36de-f9f7-41c0-be2c-cecae62363e4', 'active', '["PHYSICAL"]', 'IR', '2026-07-04 12:35:28.031501+00', '2026-07-04 12:35:28.031501+00'),
    ('0e19a753-9fa5-4a28-be01-edfeb2714696', 'dc520782-b4a1-4c3e-840a-8ce04f7bfacb', '1e7c3dd4-0e8b-4ec1-aede-2a119f3ffecc', 'acbb7f04-64d9-4c91-848f-07c6e33423d6', 'active', '["VIRTUAL"]', 'IR', '2026-07-04 12:35:28.031501+00', '2026-07-04 12:35:28.031501+00'),
    ('99ad39be-deb9-47fb-a105-dc1e1a99f302', '2813b97e-086f-47d2-b9c0-48d74e32a9c7', '27afba8d-9fa8-400d-853a-fdf35619ad3a', 'ededbdfd-8da6-4990-a6ce-f0ba821485e8', 'active', '["VIRTUAL"]', 'IR', '2026-07-04 12:35:28.031501+00', '2026-07-04 12:35:28.031501+00');

-- ============================================================
-- Additional Merchant Service development references
-- ============================================================
-- Keep these records pending: external IDs are known, but this seed does not
-- assert Merchant lifecycle, grant commercial terms, or authorize sales.
INSERT INTO bnpl.merchant_profiles (id, external_merchant_id, display_name, status, risk_tier, max_tenure_months, jurisdiction)
VALUES ('af3f5651-efcf-4f37-a16b-c5aa5dd14eff', 'dd85dc23-6a33-588e-b44b-ffe5d8cbab54', 'Merchant Service development merchant', 'pending_review', 'high', 0, 'IR');

-- VIRTUAL supplies the mandatory development presence shape; not an approval.
INSERT INTO bnpl.merchant_outlets (id, merchant_profile_id, external_merchant_id, external_outlet_id, status, presences, jurisdiction)
VALUES ('fc454a3f-5f2e-487f-8c08-cc4ef6b6d9ae', 'af3f5651-efcf-4f37-a16b-c5aa5dd14eff', 'dd85dc23-6a33-588e-b44b-ffe5d8cbab54', '00a23363-a7fc-59d6-9dac-9b5f956f32ac', 'pending_review', '["VIRTUAL"]', 'IR');

-- ============================================================
-- 3. merchant_pos_terminals (2 records)
-- ============================================================
-- POS/GPS identifiers are mapped independently so one physical outlet may own multiple devices.
INSERT INTO bnpl.merchant_pos_terminals (id, merchant_outlet_id, external_pos_gps_id, enabled, created_at, updated_at)
VALUES
    ('711ab83b-0016-4fae-a3c5-63ad7c6c07c2', '7c256ca9-c12e-480b-881f-76fa7c607b60', '6e1a2b3c-4d5e-4f6a-8b7c-9d0e1f2a3b4c', TRUE, '2026-07-04 12:35:28.031501+00', '2026-07-04 12:35:28.031501+00'),
    ('354dd0ce-93f1-4fbd-88c5-8c817630ad31', '1c3d02e9-31d7-44d7-8bac-7da32a31544d', '8517852d-0794-4ac6-b9eb-27ab333e91dc', TRUE, '2026-07-04 12:35:28.031501+00', '2026-07-04 12:35:28.031501+00');

-- ============================================================
-- 4. merchant_return_destinations (2 records)
-- ============================================================
-- Pre-registered return URLs are outlet-scoped (unique per outlet + destination_name).
INSERT INTO bnpl.merchant_return_destinations (id, merchant_outlet_id, external_merchant_id, destination_name, return_url, enabled, created_at, updated_at)
VALUES
    ('554dd0ce-93f1-4fbd-88c5-8c817630ad32', '0e19a753-9fa5-4a28-be01-edfeb2714696', '1e7c3dd4-0e8b-4ec1-aede-2a119f3ffecc', 'default', 'http://localhost:3000/bnpl/return', TRUE, '2026-07-04 12:35:28.031501+00', '2026-07-04 12:35:28.031501+00'),
    ('654dd0ce-93f1-4fbd-88c5-8c817630ad32', '99ad39be-deb9-47fb-a105-dc1e1a99f302', '27afba8d-9fa8-400d-853a-fdf35619ad3a', 'default', 'http://localhost:3000/bnpl/return', TRUE, '2026-07-04 12:35:28.031501+00', '2026-07-04 12:35:28.031501+00');

-- ============================================================
-- 5. financing_plans + versions + merchant financing/channel eligibilities
-- ============================================================
-- Merchant gates are fail-closed: checkout may only offer a plan the merchant
-- holds an approved eligibility for, through an approved purchase channel.
-- Published, active plans so local/dev checkouts work without a panel round-trip.
--   pay_in_4_upfront  pay_in_installments, 4 installments, first due at purchase
--   pay_in_3          pay_in_installments, 3 installments, no initial payment
--   pay_next_month    pay_next_month, single payment on the next Jalali month start
INSERT INTO bnpl.financing_plans (id, code, name, credit_kind, status, current_version, catalog_requestable, created_at, updated_at)
VALUES
    ('b2222222-2222-4222-8222-222222222101', 'pay_in_4_upfront', 'Pay in 4 (upfront)', 'pay_in_installments', 'active', 1, TRUE, '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00'),
    ('b2222222-2222-4222-8222-222222222201', 'pay_in_3', 'Pay in 3', 'pay_in_installments', 'active', 1, FALSE, '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00'),
    ('b2222222-2222-4222-8222-222222222301', 'pay_next_month', 'Pay next month', 'pay_next_month', 'active', 1, FALSE, '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00');


INSERT INTO bnpl.financing_plan_versions (id, plan_id, version, installment_count, initial_payment_required, schedule, created_by, created_at, published_at, published_by)
VALUES
    (
        'b2222222-2222-4222-8222-222222222102',
        'b2222222-2222-4222-8222-222222222101',
        1,
        4,
        TRUE,
        '{"installments":[{"sequence":1,"due_kind":"at_purchase"},{"sequence":2,"due_kind":"months_after_purchase","months":1},{"sequence":3,"due_kind":"months_after_purchase","months":2},{"sequence":4,"due_kind":"months_after_purchase","months":3}]}',
        'b2222222-2222-4222-8222-222222222001',
        '2026-07-04 16:00:28.973+00',
        '2026-07-04 16:00:28.973+00',
        'b2222222-2222-4222-8222-222222222001'
    ),
    (
        'b2222222-2222-4222-8222-222222222202',
        'b2222222-2222-4222-8222-222222222201',
        1,
        3,
        FALSE,
        '{"installments":[{"sequence":1,"due_kind":"months_after_purchase","months":1},{"sequence":2,"due_kind":"months_after_purchase","months":2},{"sequence":3,"due_kind":"months_after_purchase","months":3}]}',
        'b2222222-2222-4222-8222-222222222001',
        '2026-07-04 16:00:28.973+00',
        '2026-07-04 16:00:28.973+00',
        'b2222222-2222-4222-8222-222222222001'
    ),
    (
        'b2222222-2222-4222-8222-222222222302',
        'b2222222-2222-4222-8222-222222222301',
        1,
        1,
        FALSE,
        '{"installments":[{"sequence":1,"due_kind":"next_jalali_month_start"}]}',
        'b2222222-2222-4222-8222-222222222001',
        '2026-07-04 16:00:28.973+00',
        '2026-07-04 16:00:28.973+00',
        'b2222222-2222-4222-8222-222222222001'
    );

-- Damz: every seeded plan, online + pos. DMart: pay_in_4_upfront, online only.
INSERT INTO bnpl.merchant_financing_eligibilities (id, merchant_profile_id, financing_plan_id, financing_plan_version_id, status, requested_at, decided_at, created_at, updated_at)
VALUES
    ('b2222222-2222-4222-8222-222222222401', 'dc520782-b4a1-4c3e-840a-8ce04f7bfacb', 'b2222222-2222-4222-8222-222222222101', 'b2222222-2222-4222-8222-222222222102', 'approved', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00'),
    ('b2222222-2222-4222-8222-222222222402', 'dc520782-b4a1-4c3e-840a-8ce04f7bfacb', 'b2222222-2222-4222-8222-222222222201', 'b2222222-2222-4222-8222-222222222202', 'approved', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00'),
    ('b2222222-2222-4222-8222-222222222403', 'dc520782-b4a1-4c3e-840a-8ce04f7bfacb', 'b2222222-2222-4222-8222-222222222301', 'b2222222-2222-4222-8222-222222222302', 'approved', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00'),
    ('b2222222-2222-4222-8222-222222222411', '2813b97e-086f-47d2-b9c0-48d74e32a9c7', 'b2222222-2222-4222-8222-222222222101', 'b2222222-2222-4222-8222-222222222102', 'approved', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00');

INSERT INTO bnpl.merchant_purchase_channel_eligibilities (id, merchant_profile_id, channel, status, requested_at, decided_at, created_at, updated_at)
VALUES
    ('b2222222-2222-4222-8222-222222222501', 'dc520782-b4a1-4c3e-840a-8ce04f7bfacb', 'online', 'approved', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00'),
    ('b2222222-2222-4222-8222-222222222502', 'dc520782-b4a1-4c3e-840a-8ce04f7bfacb', 'pos', 'approved', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00'),
    ('b2222222-2222-4222-8222-222222222511', '2813b97e-086f-47d2-b9c0-48d74e32a9c7', 'online', 'approved', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00');

-- ============================================================
-- 6. merchant_terminals + credentials + permissions (Damz, DMart)
-- ============================================================
-- Deterministic partner terminals for local/dev so engineers do not need to
-- call Provision each time. Plaintext API keys are documented here ONLY because
-- credentials store an irreversible peppered HMAC and are never returned again.
--
-- Pepper must match MERCHANT_TERMINAL_API_KEY_PEPPER_KEYS active key "v1":
--   v1:dev-only-merchant-terminal-api-key-pepper-32b
-- Hash form: hmac-sha256:v1:<hex>. Credentials stay active until rotated
-- (no automatic TTL in schema; suitable for long-lived local/dev use).
--
-- One effective terminal per outlet. Damz virtual outlet and DMart virtual outlet.
-- Both outlets are VIRTUAL, so both terminals carry the trusted channel online.
--
-- Damz (outlet 0e19a753-...):
--   X-Terminal-Id: 1000000001
--   X-API-Key:     bnpl_ZGV2LWRhbXotcGFydG5lci1hcGkta2V5LXYxISEhISE
-- DMart (outlet 99ad39be-...):
--   X-Terminal-Id: 1000000002
--   X-API-Key:     bnpl_ZGV2LWRtYXJ0LXBhcnRuZXItYXBpLWtleS12MSEhISE
INSERT INTO bnpl.merchant_terminals (id, merchant_outlet_id, external_merchant_id, terminal_id, channel, status, created_at, updated_at)
VALUES
    ('a1111111-1111-4111-8111-111111111101', '0e19a753-9fa5-4a28-be01-edfeb2714696', '1e7c3dd4-0e8b-4ec1-aede-2a119f3ffecc', 1000000001, 'online', 'active', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00'),
    ('a1111111-1111-4111-8111-111111111201', '99ad39be-deb9-47fb-a105-dc1e1a99f302', '27afba8d-9fa8-400d-853a-fdf35619ad3a', 1000000002, 'online', 'active', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00');
INSERT INTO bnpl.merchant_terminal_credentials (
    id, merchant_terminal_id, version, api_key_hash, status, created_at, activated_at, updated_at
)
VALUES
    (
        'a1111111-1111-4111-8111-111111111102',
        'a1111111-1111-4111-8111-111111111101',
        1,
        'hmac-sha256:v1:f6db9ec0968be31254a5a8352895374681c4879ad9dbd919336527459ad51df1',
        'active',
        '2026-07-04 16:00:28.973+00',
        '2026-07-04 16:00:28.973+00',
        '2026-07-04 16:00:28.973+00'
    ),
    (
        'a1111111-1111-4111-8111-111111111202',
        'a1111111-1111-4111-8111-111111111201',
        1,
        'hmac-sha256:v1:4c18fe1877e370514f1fc273d14cf283c6197dd9df2115f8402db5e17435e493',
        'active',
        '2026-07-04 16:00:28.973+00',
        '2026-07-04 16:00:28.973+00',
        '2026-07-04 16:00:28.973+00'
    );

INSERT INTO bnpl.merchant_terminal_permissions (id, merchant_terminal_id, permission, created_at, revoked_at)
VALUES
    ('a1111111-1111-4111-8111-111111111111', 'a1111111-1111-4111-8111-111111111101', 'bnpl:checkoutsessions:create:merchant', '2026-07-04 16:00:28.973+00', NULL),
    ('a1111111-1111-4111-8111-111111111112', 'a1111111-1111-4111-8111-111111111101', 'bnpl:checkoutsessions:read:merchant', '2026-07-04 16:00:28.973+00', NULL),
    ('a1111111-1111-4111-8111-111111111113', 'a1111111-1111-4111-8111-111111111101', 'bnpl:checkoutreturndestinations:manage:merchant', '2026-07-04 16:00:28.973+00', NULL),
    ('a1111111-1111-4111-8111-111111111211', 'a1111111-1111-4111-8111-111111111201', 'bnpl:checkoutsessions:create:merchant', '2026-07-04 16:00:28.973+00', NULL),
    ('a1111111-1111-4111-8111-111111111212', 'a1111111-1111-4111-8111-111111111201', 'bnpl:checkoutsessions:read:merchant', '2026-07-04 16:00:28.973+00', NULL),
    ('a1111111-1111-4111-8111-111111111213', 'a1111111-1111-4111-8111-111111111201', 'bnpl:checkoutreturndestinations:manage:merchant', '2026-07-04 16:00:28.973+00', NULL);
