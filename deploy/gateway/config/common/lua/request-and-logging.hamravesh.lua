local function set_safe_access_log_path(request_handle, headers)
  local path = string.match(headers:get(":path") or "", "^[^?]*")
  path = string.gsub(path, "%%(%x%x)", function(byte)
    return string.char(tonumber(byte, 16))
  end)
  local host = string.lower(headers:get(":authority") or "")
  host = string.gsub(host, ":%d+$", "")

  local metadata = request_handle:streamInfo():dynamicMetadata()
  -- Unknown/ambiguous targets and pre-Lua rejections use the reduced logger.
  if string.sub(path, 1, 1) ~= "/" or string.find(path, "[%%?#%c\\]")
      or string.find(path, "//", 1, true) or string.find(path, "/./", 1, true)
      or string.find(path, "/../", 1, true) or string.match(path, "/%.%.?$") then
    return
  end

  local label = nil
  if host == "s.dev.dlend.ir" then
    label = "/[REDACTED]"
  elseif access_log_has_prefix(path, "/oidc")
      or access_log_has_prefix(path, "/merchants/onboarding")
      or access_log_has_prefix(path, "/api/v1/payment-sessions")
      or access_log_has_prefix(path, "/api/v1/payment-callbacks") then
    return
  else
    local family = string.match(path, "^/api/v%d+/([^/]+)")
    if family == "merchant-onboarding" or family == "merchant-guest"
        or family == "merchant-signup" or family == "auth"
        or family == "subjects" or family == "sessions" or family == "memberships" then
      return
    end

    if string.find(path, "/payment/links", 1, true)
        or string.find(path, "/mpl_", 1, true) then
      label = "/payment/links/[REDACTED]"
    elseif string.find(path, "/checkout-sessions", 1, true)
        or string.find(path, "/cs_", 1, true) then
      label = "/checkout-sessions/[REDACTED]"
    elseif access_log_exact_paths[path] then
      label = path
    else
      for _, prefix in ipairs(access_log_route_families) do
        if access_log_has_prefix(path, prefix) then
          label = path == prefix and prefix or prefix .. "/[REDACTED]"
          break
        end
      end
    end
  end

  if label ~= nil then
    metadata:set("bnpl.safe_access_log", "path", label)
    metadata:set("bnpl.safe_access_log", "general", true)
  end
end

function envoy_on_request(request_handle)
  -- Request bodies are not read or logged: they carry passwords, OTP codes
  -- and identity numbers, and buffering them breaks document uploads.
  local headers = request_handle:headers()
  set_safe_access_log_path(request_handle, headers)

  -- Caller-supplied trusted headers are never forwarded.
  remove_trusted_headers(headers)

  local metadata = request_handle
    :streamInfo()
    :dynamicMetadata()
    :get("envoy.filters.http.jwt_authn")

  if metadata == nil then
    return
  end

  local claims = metadata["verified_jwt"]

  if claims == nil then
    return
  end

  local token_type = non_empty_string(claims["typ"])

  if token_type ~= "access" then
    reject_invalid_principal(
      request_handle,
      "typ must be access"
    )
    return
  end

  local subject_id = non_empty_string(claims["sub"])
  local session_id = non_empty_string(claims["sid"])

  if subject_id == nil then
    reject_invalid_principal(
      request_handle,
      "sub is required"
    )
    return
  end

  if session_id == nil then
    reject_invalid_principal(
      request_handle,
      "sid is required"
    )
    return
  end

  local roles = claims["roles"]
  if roles ~= nil and canonical_list(roles) == nil then
    reject_invalid_principal(
      request_handle,
      "roles must be a non-empty string array"
    )
    return
  end

  local permissions = claims["permissions"]
  if permissions ~= nil then
    if type(permissions) ~= "table" then
      reject_invalid_principal(
        request_handle,
        "permissions must be a string array"
      )
      return
    end

    -- Empty arrays are valid. Non-empty arrays must contain strings.
    for _, permission in ipairs(permissions) do
      if type(permission) ~= "string" then
        reject_invalid_principal(
          request_handle,
          "permissions must be a string array"
        )
        return
      end
    end
  end

  -- auth_mobile_number is Identity's canonical E.164 mobile claim.
  -- Forwarded as x-auth-mobile-number for BNPL customer-credit routes
  -- (ResolveCustomerByMobile → CRS customer_id). Required on
  -- /api/vN/customer-credit/**; optional on other authenticated paths.
  local mobile_number = non_empty_string(claims["auth_mobile_number"])
  local require_mobile = customer_credit_path(headers:get(":path"))
  if require_mobile and mobile_number == nil then
    reject_invalid_principal(
      request_handle,
      "auth_mobile_number is required for customer credit"
    )
    return
  end

  if mobile_number ~= nil then
    if string.match(mobile_number, "^%+[0-9]+$") == nil
      or string.len(mobile_number) < 9
      or string.len(mobile_number) > 16 then
      reject_invalid_principal(
        request_handle,
        "auth_mobile_number must be canonical E.164"
      )
      return
    end
  end

  -- Gateway proof is added only after the verified JWT
  -- satisfies the canonical Identity principal contract.
  headers:replace(
    "x-internal-auth-gateway-proof",
    "__DPAY_GATEWAY_TRUST_PROOF__"
  )

  headers:replace(
    "x-auth-subject-id",
    subject_id
  )

  put_optional_string(
    headers,
    "x-auth-subject-type",
    claims["subject_type"]
  )

  headers:replace(
    "x-auth-session-id",
    session_id
  )

  put_optional_string(
    headers,
    "x-auth-tenant-id",
    claims["tid"]
  )

  put_optional_string(
    headers,
    "x-auth-context-id",
    claims["ctx"]
  )

  put_optional_string(
    headers,
    "x-auth-membership-id",
    claims["mid"]
  )

  local business_line = non_empty_string(claims["business_line"])
  if business_line == nil then
    business_line = non_empty_string(claims["product"])
  end

  put_optional_string(
    headers,
    "x-auth-business-line",
    business_line
  )

  put_optional_string(
    headers,
    "x-auth-client-id",
    claims["client_id"]
  )

  put_optional_list(
    headers,
    "x-auth-roles",
    roles
  )

  put_optional_list(
    headers,
    "x-auth-permissions",
    permissions
  )

  put_optional_string(
    headers,
    "x-auth-mobile-number",
    mobile_number
  )
end

-- HTTP reason phrases are not exposed as a native Envoy access-log operator.
-- Derive the standard phrase from the final HTTP :status pseudo-header.
