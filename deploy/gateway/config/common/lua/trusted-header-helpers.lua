local function remove_trusted_headers(headers)
  headers:remove("x-auth-subject-id")
  headers:remove("x-auth-subject-type")
  headers:remove("x-auth-session-id")
  headers:remove("x-auth-tenant-id")
  headers:remove("x-auth-context-id")
  headers:remove("x-auth-membership-id")
  headers:remove("x-auth-business-line")
  headers:remove("x-auth-client-id")
  headers:remove("x-auth-roles")
  headers:remove("x-auth-permissions")
  headers:remove("x-auth-mobile-number")
  headers:remove("x-auth-merchant-id")
  headers:remove("x-auth-outlet-scope")
  headers:remove("x-auth-outlet-ids")
  headers:remove("x-internal-auth-gateway-proof")
  headers:remove("x-internal-signup-client-ip")
  headers:remove("x-internal-signup-proxy-proof")
  headers:remove("x-internal-payment-link-client-ip")
  headers:remove("x-internal-payment-link-proxy-proof")
end

local function non_empty_string(value)
  if type(value) ~= "string" then
    return nil
  end

  local normalized = string.match(value, "^%s*(.-)%s*$")

  if normalized == nil or normalized == "" then
    return nil
  end

  return normalized
end

local function canonical_list(value)
  if value == nil then
    return nil
  end

  if type(value) ~= "table" then
    return nil
  end

  local normalized = {}

  for _, item in ipairs(value) do
    local item_value = non_empty_string(item)

    if item_value == nil then
      return nil
    end

    table.insert(normalized, item_value)
  end

  if #normalized == 0 then
    return nil
  end

  return table.concat(normalized, ",")
end

local function put_optional_string(
  headers,
  header_name,
  claim_value
)
  local value = non_empty_string(claim_value)

  if value ~= nil then
    headers:replace(header_name, value)
  end
end

local function put_optional_list(
  headers,
  header_name,
  claim_value
)
  local value = canonical_list(claim_value)

  if value ~= nil then
    headers:replace(header_name, value)
  end
end

