-- Merchant gates are fail-closed: checkout may only offer a plan the merchant
-- holds an approved eligibility for, through an approved purchase channel.
-- Development bootstraps only the published financing catalog. Onboard each
-- merchant and obtain the required approvals before attempting checkout.
-- The fixed audit subject is synthetic bootstrap provenance, not an actor credential.
--   pay_in_4_upfront  pay_in_installments, 4 installments, first due at purchase
--   pay_in_3          pay_in_installments, 3 installments, no initial payment
--   pay_next_month    pay_next_month, single payment on the next Jalali month start
INSERT INTO bnpl.financing_plans (
    id, code, name, credit_kind, status, current_version, catalog_requestable, created_at, updated_at
)
VALUES
(
    '501f9ef2-e133-4a73-aba6-f1fe6d4eb793',
    'pay_in_4_upfront',
    'Pay in 4 (upfront)',
    'pay_in_installments',
    'active',
    1,
    TRUE,
    '2026-07-04 16:00:28.973+00',
    '2026-07-04 16:00:28.973+00'
),
(
    '9541afe7-57ba-4ef0-96f7-3839f05c8441',
    'pay_in_3',
    'Pay in 3',
    'pay_in_installments',
    'active',
    1,
    FALSE,
    '2026-07-04 16:00:28.973+00',
    '2026-07-04 16:00:28.973+00'
),
(
    '58a81bef-cb61-4f5b-90c8-9331caf51efe',
    'pay_next_month',
    'Pay next month',
    'pay_next_month',
    'active',
    1,
    FALSE,
    '2026-07-04 16:00:28.973+00',
    '2026-07-04 16:00:28.973+00'
);


INSERT INTO bnpl.financing_plan_versions (
    id,
    plan_id,
    version,
    installment_count,
    initial_payment_required,
    schedule,
    created_by,
    created_at,
    published_at,
    published_by
)
VALUES
(
    'bb33d4a5-4f62-44b5-b206-427bab9fb5b7',
    '501f9ef2-e133-4a73-aba6-f1fe6d4eb793',
    1,
    4,
    TRUE,
    '{"installments":[{"sequence":1,"due_kind":"at_purchase"},{"sequence":2,"due_kind":"months_after_purchase","months":1},{"sequence":3,"due_kind":"months_after_purchase","months":2},{"sequence":4,"due_kind":"months_after_purchase","months":3}]}',
    '5a95cce4-290e-4684-972b-ee94b22fd035',
    '2026-07-04 16:00:28.973+00',
    '2026-07-04 16:00:28.973+00',
    '5a95cce4-290e-4684-972b-ee94b22fd035'
),
(
    '07cbd6bd-3c49-4b1f-bb3e-d421860e900e',
    '9541afe7-57ba-4ef0-96f7-3839f05c8441',
    1,
    3,
    FALSE,
    '{"installments":[{"sequence":1,"due_kind":"months_after_purchase","months":1},{"sequence":2,"due_kind":"months_after_purchase","months":2},{"sequence":3,"due_kind":"months_after_purchase","months":3}]}',
    '5a95cce4-290e-4684-972b-ee94b22fd035',
    '2026-07-04 16:00:28.973+00',
    '2026-07-04 16:00:28.973+00',
    '5a95cce4-290e-4684-972b-ee94b22fd035'
),
(
    '3a3ec0f3-2ca1-4261-9151-98e56ec29480',
    '58a81bef-cb61-4f5b-90c8-9331caf51efe',
    1,
    1,
    FALSE,
    '{"installments":[{"sequence":1,"due_kind":"next_jalali_month_start"}]}',
    '5a95cce4-290e-4684-972b-ee94b22fd035',
    '2026-07-04 16:00:28.973+00',
    '2026-07-04 16:00:28.973+00',
    '5a95cce4-290e-4684-972b-ee94b22fd035'
);
