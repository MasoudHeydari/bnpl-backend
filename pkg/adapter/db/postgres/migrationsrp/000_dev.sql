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
INSERT INTO bnpl.merchant_outlets (id, merchant_profile_id, external_merchant_id, external_outlet_id, status, presences, jurisdiction, offer_preparation_mode, created_at, updated_at)
VALUES
    ('7c256ca9-c12e-480b-881f-76fa7c607b60', 'dc520782-b4a1-4c3e-840a-8ce04f7bfacb', '1e7c3dd4-0e8b-4ec1-aede-2a119f3ffecc', 'f316f4d5-a614-4a54-bf1d-4441e5c9a98b', 'active', '["PHYSICAL"]', 'IR', 'on_start', '2026-07-04 12:35:28.031501+00', '2026-07-04 12:35:28.031501+00'),
    ('1c3d02e9-31d7-44d7-8bac-7da32a31544d', 'dc520782-b4a1-4c3e-840a-8ce04f7bfacb', '1e7c3dd4-0e8b-4ec1-aede-2a119f3ffecc', 'faae36de-f9f7-41c0-be2c-cecae62363e4', 'active', '["PHYSICAL"]', 'IR', 'on_start', '2026-07-04 12:35:28.031501+00', '2026-07-04 12:35:28.031501+00'),
    ('0e19a753-9fa5-4a28-be01-edfeb2714696', 'dc520782-b4a1-4c3e-840a-8ce04f7bfacb', '1e7c3dd4-0e8b-4ec1-aede-2a119f3ffecc', 'acbb7f04-64d9-4c91-848f-07c6e33423d6', 'active', '["VIRTUAL"]', 'IR', 'on_start', '2026-07-04 12:35:28.031501+00', '2026-07-04 12:35:28.031501+00'),
    ('99ad39be-deb9-47fb-a105-dc1e1a99f302', '2813b97e-086f-47d2-b9c0-48d74e32a9c7', '27afba8d-9fa8-400d-853a-fdf35619ad3a', 'ededbdfd-8da6-4990-a6ce-f0ba821485e8', 'active', '["VIRTUAL"]', 'IR', 'on_start', '2026-07-04 12:35:28.031501+00', '2026-07-04 12:35:28.031501+00');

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
-- 5. merchant_credit_kind_eligibilities
-- ============================================================
-- Credit kinds are fail-closed until explicitly enabled. Damz can sell
-- pay_in_installments in local/dev without a panel round-trip.
INSERT INTO bnpl.merchant_credit_kind_eligibilities (merchant_profile_id, credit_kind, enabled, updated_at)
VALUES
    ('dc520782-b4a1-4c3e-840a-8ce04f7bfacb', 'pay_in_installments', TRUE, '2026-07-04 16:00:28.973+00');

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
--
-- Damz (outlet 0e19a753-...):
--   X-Terminal-Id: 1000000001
--   X-API-Key:     bnpl_ZGV2LWRhbXotcGFydG5lci1hcGkta2V5LXYxISEhISE
-- DMart (outlet 99ad39be-...):
--   X-Terminal-Id: 1000000002
--   X-API-Key:     bnpl_ZGV2LWRtYXJ0LXBhcnRuZXItYXBpLWtleS12MSEhISE
INSERT INTO bnpl.merchant_terminals (id, merchant_outlet_id, external_merchant_id, terminal_id, status, created_at, updated_at)
VALUES
    ('a1111111-1111-4111-8111-111111111101', '0e19a753-9fa5-4a28-be01-edfeb2714696', '1e7c3dd4-0e8b-4ec1-aede-2a119f3ffecc', 1000000001, 'active', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00'),
    ('a1111111-1111-4111-8111-111111111201', '99ad39be-deb9-47fb-a105-dc1e1a99f302', '27afba8d-9fa8-400d-853a-fdf35619ad3a', 1000000002, 'active', '2026-07-04 16:00:28.973+00', '2026-07-04 16:00:28.973+00');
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

-- -- ============================================================
-- -- 6. policy_assignment_imports (1 record)
-- -- ============================================================
-- INSERT INTO bnpl.policy_assignment_imports (id, import_type, source_file, status, total_count, success_count, failure_count, created_by, created_at, completed_at)
--     VALUES ('a3dbcc4e-defe-47f2-91a8-ef6a77e8381c', 'trusted_customers', 'trusted-subjects.csv', 'completed', 1, 1, 0, 'dev.masoud1997@gmail.com', '2026-09-22 15:53:26.77377+00', '2026-09-22 15:53:26.804507+00');
--
-- -- ============================================================
-- -- 7. policy_assignment_import_items (1 record)
-- -- ============================================================
-- INSERT INTO bnpl.policy_assignment_import_items (id, import_id, row_number, subject_id, mobile_hash, status, error_code, error_message, created_at, updated_at)
--     VALUES ('4473bef2-e3bd-42b7-83a8-19f5aa93805c', 'a3dbcc4e-defe-47f2-91a8-ef6a77e8381c', 2, '3ee847e6-2654-4537-931b-99ece376a35e', 'hmac-sha256:v1:0000000000000000000000000000000000000000000000000000000000000000', 'succeeded', NULL, NULL, '2026-09-22 15:53:26.77377+00', '2026-09-22 15:53:26.794102+00');
--
-- -- ============================================================
-- -- 8. policy_assignments (2 records)
-- -- ============================================================
-- INSERT INTO bnpl.policy_assignments (id, subject_type, subject_id, policy_family, policy_id, policy_version, reason, source, valid_from, valid_until, created_by, created_at, updated_at)
-- VALUES
--     ('6a12f533-23ef-4fa6-ae4e-30d58489ce89', 'customer', '3ee847e6-2654-4537-931b-99ece376a35e', 'checkout', 'checkout_contract_approval', 'v2', 'trusted_customer', 'csv_import', '2026-09-22 15:53:26.794102+00', NULL, 'dev.masoud1997@gmail.com', '2026-09-22 15:53:26.794102+00', '2026-09-22 15:53:26.794102+00'),
--     ('829a7f54-dfd6-4177-8d9a-110e2c9b83f6', 'customer', '3ee847e6-2654-4537-931b-99ece376a35e', 'initial_credit_limit', 'customer_default_initial_limit', 'v2', 'trusted_customer', 'csv_import', '2026-09-22 15:53:26.794102+00', NULL, 'dev.masoud1997@gmail.com', '2026-09-22 15:53:26.794102+00', '2026-09-22 15:53:26.794102+00');
