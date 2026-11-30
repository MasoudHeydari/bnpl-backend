# BNPL permission codes

The wire code is a colon-delimited sequence of nonempty segments. Each segment
uses only lowercase ASCII letters `a-z` and digits `0-9`. Hyphens, underscores,
whitespace and uppercase letters are not permitted. The catalog in
`pkg/core/permission` is authoritative; unknown codes do not grant permissions.

Examples: `bnpl:merchantprofile:read:merchant`,
`bnpl:merchantterminals:manage:merchant`, `bnpl:checkoutsessions:create:merchant`.

Identity/FC must issue the exact catalog codes; old hyphenated codes are not
aliases. Regenerate API documentation after changing source annotations.

## Catalog in this phase

```text
bnpl:audits:read:any
bnpl:outlets:read:any
bnpl:outlets:read:merchant
bnpl:outlets:read:outlet
bnpl:checkoutreturndestinations:manage:merchant
bnpl:checkoutsessions:create:outlet
bnpl:checkoutsessions:create:merchant
bnpl:checkoutsessions:read:outlet
bnpl:checkoutsessions:read:merchant
bnpl:checkoutsessions:read:self
bnpl:checkoutsessions:start:self
bnpl:consents:create:self
bnpl:consents:read:self
bnpl:contracts:approve
bnpl:contracts:cancel:any
bnpl:contracts:cancel:self
bnpl:contracts:create:onbehalf
bnpl:contracts:create:self
bnpl:contracts:override:any
bnpl:contracts:read:any
bnpl:contracts:read:outlet
bnpl:contracts:read:merchant
bnpl:contracts:read:self
bnpl:contracts:reject
bnpl:contracts:submit:onbehalf
bnpl:contracts:submit:self
bnpl:credit:allocations:manage:any
bnpl:credit:allocations:read:any
bnpl:credit:requests:read:any
bnpl:creditlimits:create:self
bnpl:creditlimits:read:any
bnpl:creditlimits:read:self
bnpl:creditlimits:update:any
bnpl:customers:block:any
bnpl:customers:read:any
bnpl:customers:unblock:any
bnpl:decisions:create:onbehalf
bnpl:decisions:create:self
bnpl:decisions:override:any
bnpl:decisions:read:any
bnpl:decisions:read:self
bnpl:installments:read:any
bnpl:installments:read:self
bnpl:installments:reschedule:any
bnpl:merchantprofile:read:merchant
bnpl:merchants:creditkinds:update:any
bnpl:merchants:read:any
bnpl:merchantterminals:manage:merchant
bnpl:merchantterminals:read:merchant
bnpl:payments:read:any
bnpl:payments:read:outlet
bnpl:payments:read:merchant
bnpl:payments:read:self
bnpl:payments:refund:any
bnpl:payments:start:self
bnpl:repaymentplans:read:any
bnpl:repaymentplans:read:self
bnpl:reports:export:any
bnpl:reports:read:any
bnpl:reports:read:merchant
bnpl:settlements:read:merchant
bnpl:stores:read:any
bnpl:stores:read:merchant
```

Outlet-specific route and permission changes belong to the Outlet/Terminal refactoring; the list above reflects the current code, not the final Gateway route matrix.
