-- Access logs contain only fixed route labels, never request-derived suffixes.
local access_log_exact_paths = {
  ["/healthz"] = true,
  ["/healthz/live"] = true,
  ["/healthz/ready"] = true,
  ["/swagger/auth-api.yaml"] = true,
  ["/identity/swagger/auth-api.yaml"] = true,
  ["/identity/swagger"] = true,
  ["/identity/openapi"] = true,
  ["/.well-known/jwks.json"] = true,
  ["/api/v1/admin/agreements/generate"] = true,
}

local access_log_route_families = {
  "/api/v1/admin/merchant/purchase-channel-eligibilities",
  "/api/v1/admin/merchant/financing-eligibilities",
  "/api/v1/admin/merchant/participation-requests",
  "/api/v1/admin/signing-authorities",
  "/api/v1/admin/agreement-templates",
  "/api/v1/admin/business-partners",
  "/api/v1/admin/agreements",
  "/api/v1/admin/policies",
  "/api/v1/admin/decisions",
  "/api/v1/admin/merchants",
  "/api/v1/admin/master-agreements",
  "/api/v1/admin/acceptance-point-annexes",
  "/api/v1/credits",
  "/api/v1/credit-requests",
  "/api/v1/repayment-batches",
  "/api/v1/payout-destinations",
  "/api/v1/installments",
  "/api/v1/contracts",
  "/api/v1/payments",
  "/api/v1/partner",
  "/api/v1/merchant",
  "/bnpl/swagger",
  "/merchant/swagger",
  "/geography/countries",
}

local function access_log_has_prefix(path, prefix)
  return path == prefix or string.sub(path, 1, #prefix + 1) == prefix .. "/"
end

