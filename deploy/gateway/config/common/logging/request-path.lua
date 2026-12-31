local function set_safe_access_log_path(request_handle, headers)
  local path = string.match(headers:get(":path") or "", "^[^?]*")
  path = string.gsub(path, "%%(%x%x)", function(byte)
    return string.char(tonumber(byte, 16))
  end)
  local host = string.lower(headers:get(":authority") or "")
  host = string.gsub(host, ":%d+$", "")

  local metadata = request_handle:streamInfo():dynamicMetadata()
  -- Leave the logged path unset for unknown or ambiguous targets.
  if string.sub(path, 1, 1) ~= "/" or string.find(path, "[%%?#%c\\]")
      or string.find(path, "//", 1, true) or string.find(path, "/./", 1, true)
      or string.find(path, "/../", 1, true) or string.match(path, "/%.%.?$") then
    return
  end

  local label = nil
  if host == "dev.dlend.ir" or host == "s.dev.dlend.ir"
      or access_log_has_prefix(path, "/s") then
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

    if string.find(path, "/payment-links", 1, true)
        or string.find(path, "/payment/links", 1, true)
        or string.find(path, "/mpl_", 1, true) then
      label = "/payment-links/[REDACTED]"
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
  end
end
