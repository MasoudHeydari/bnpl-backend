local function forward_verified_principal(request_handle, headers)
  -- Caller-supplied trusted headers are never forwarded.
  remove_trusted_headers(headers)

  local path = (headers:get(":path") or ""):match("^[^?]*")
  if headers:get(":method") == "POST" and path == "/api/v1/merchant-onboarding/phone-challenges" then
    -- This public entry has no Identity principal. The selected route adds
    -- only its own signup proof and client IP after the request filters.
    local internal_headers = {}
    for name, _ in pairs(headers) do
      if name:sub(1, 7) == "x-auth-" or name:sub(1, 11) == "x-internal-" then
        table.insert(internal_headers, name)
      end
    end

    for _, name in ipairs(internal_headers) do
      headers:remove(name)
    end

    return
  end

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
end
