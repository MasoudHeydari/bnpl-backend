package financingplanfixture

import "github.com/google/uuid"

// Stable catalog IDs mirror assets/db and 000_dev.sql so fixtures can join
// contracts / checkout_decision_allocations without inventing new plan rows.
var (
	PayIn4UpfrontPlanID    = uuid.MustParse("b2222222-2222-4222-8222-222222222101")
	PayIn4UpfrontVersionID = uuid.MustParse("b2222222-2222-4222-8222-222222222102")
	PayIn3PlanID           = uuid.MustParse("b2222222-2222-4222-8222-222222222201")
	PayIn3VersionID        = uuid.MustParse("b2222222-2222-4222-8222-222222222202")
	PayNextMonthPlanID     = uuid.MustParse("b2222222-2222-4222-8222-222222222301")
	PayNextMonthVersionID  = uuid.MustParse("b2222222-2222-4222-8222-222222222302")
	SeedActorSubjectID     = uuid.MustParse("b2222222-2222-4222-8222-222222222001")
)

// SeedSQL inserts the three published plans used by checkout fixtures.
// Callers must run it after 000_schema.sql and before contracts / allocations.
const SeedSQL = `
INSERT INTO financing_plans (id, code, name, credit_kind, status, current_version, created_at, updated_at)
VALUES
    ('b2222222-2222-4222-8222-222222222101', 'pay_in_4_upfront', 'Pay in 4 (upfront)', 'pay_in_installments', 'active', 1, now(), now()),
    ('b2222222-2222-4222-8222-222222222201', 'pay_in_3', 'Pay in 3', 'pay_in_installments', 'active', 1, now(), now()),
    ('b2222222-2222-4222-8222-222222222301', 'pay_next_month', 'Pay next month', 'pay_next_month', 'active', 1, now(), now())
ON CONFLICT (id) DO NOTHING;

INSERT INTO financing_plan_versions (id, plan_id, version, installment_count, initial_payment_required, schedule, created_by, created_at, published_at, published_by)
VALUES
    (
        'b2222222-2222-4222-8222-222222222102',
        'b2222222-2222-4222-8222-222222222101',
        1,
        4,
        TRUE,
        '{"installments":[{"sequence":1,"due_kind":"at_purchase"},{"sequence":2,"due_kind":"months_after_purchase","months":1},{"sequence":3,"due_kind":"months_after_purchase","months":2},{"sequence":4,"due_kind":"months_after_purchase","months":3}]}',
        'b2222222-2222-4222-8222-222222222001',
        now(),
        now(),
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
        now(),
        now(),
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
        now(),
        now(),
        'b2222222-2222-4222-8222-222222222001'
    )
ON CONFLICT (id) DO NOTHING;
`
