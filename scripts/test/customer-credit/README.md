# Customer credit preparation

This is separate from Merchant onboarding. Use an isolated loopback gateway
with a valid `BNPL_ADMIN_JWT` for allocation setup and a different
`BNPL_CUSTOMER_JWT` containing the customer's authorized mobile claim. The
Customer Reference provider must resolve the customer and mobile correctly.
The script does not create customers in that provider, invent identity, or
modify account records directly. Use synthetic customer data only in a fake
fixture that the isolated provider actually resolves.

```bash
p=scripts/test/customer-credit/run_customer_credit_flow.sh
"$p" --help
"$p" register-eligibility # prompts for test national code and mobile without echo
"$p" allocate --eligibility-id "$ELIGIBILITY_ID" --kind pay_in_installments --limit-minor 90000000
"$p" allocate --eligibility-id "$ELIGIBILITY_ID" --kind pay_next_month --limit-minor 25000000
"$p" initiate --kind pay_in_installments
"$p" initiate --kind pay_next_month
"$p" status --kind pay_in_installments
"$p" status --kind pay_next_month
```

For admin writes use a private context (`mkdir -m 700 -p scripts/test/.local`,
then `export BNPL_FLOW_STATE_FILE=scripts/test/.local/customer.json`) or provide
a deliberate stable `--replay-key` UUID for each operation. Non-interactive
mutations require `--confirm-write`.

Non-interactive eligibility registration expects `BNPL_TEST_NATIONAL_CODE` and
`BNPL_TEST_MOBILE_E164` via a private environment. A group is optional;
`groups` lists known groups and `put-group --group … --group-name … --enable`
explicitly configures an existing isolated test grouping. For group-level
allocation use `allocate --scope group --group …`; that rule affects the
entire group. `rules`, `defaults` and `eligibility --eligibility-id …` inspect
configurations. Initial-credit policy and other prerequisites still apply;
these commands do not override them.

| Actions | Route | Permission |
| --- | --- | --- |
| Groups, rules, defaults, eligibility lookup | GET `/api/v1/admin/credits/{groups,allocation/rules,allocation/defaults,eligibility/{id}}` | `bnpl:credit:allocations:read:any` |
| Group, eligibility and rule writes | PUT `/api/v1/admin/credits/{groups/{code},eligibility,allocation/rules}` | `bnpl:credit:allocations:manage:any` |
| Initiate one credit product | POST `/api/v1/customer-credit/initiate?credit_kind=…` (no body) | `bnpl:creditlimits:create:self` |
| Read one credit product | GET `/api/v1/customer-credit?credit_kind=…` | `bnpl:creditlimits:read:self` |

Reuse the original `--replay-key` and identical body for an admin write retry.
Customer initiation has no client idempotency-key contract; verify the status
of that product before deciding to repeat. A 202 means a pending request, never
an awarded limit. Even an awarded limit does not guarantee checkout; verify the
product's spendable amount, status, and purchase permission separately.
No synthetic approval or transfer between the two credit products is performed.
