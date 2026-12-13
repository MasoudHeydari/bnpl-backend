local function customer_credit_path(path)
  local bare = string.match(path or "", "^[^?]*")
  if bare == nil then
    return false
  end
  return string.match(bare, "^/api/v%d+/customer%-credit") ~= nil
end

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
  "/api/v1/admin/merchant/purchasechanneleligibilities",
  "/api/v1/admin/merchant/financingeligibilities",
  "/api/v1/admin/merchant/participations",
  "/api/v1/admin/signingauthorities",
  "/api/v1/admin/agreementtemplates",
  "/api/v1/admin/business/partners",
  "/api/v1/admin/agreements",
  "/api/v1/admin/policies",
  "/api/v1/admin/policy",
  "/api/v1/customer-credit",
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

