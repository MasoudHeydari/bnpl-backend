-- Development only. The entrypoint selects all public requests (*), one path, or off.
local body_log_path = "__DPAY_DEV_LOG_BODY_PATH__"
local body_log_limit = 4096
local body_log_namespace = "bnpl.dev_body_log"

local function utf8_text(value)
  local size = #value
  local i = 1
  while i <= size do
    local first = string.byte(value, i)
    if first < 0x80 then
      i = i + 1
    else
      local count, min, max
      if first >= 0xC2 and first <= 0xDF then
        count, min, max = 1, 0x80, 0xBF
      elseif first >= 0xE0 and first <= 0xEF then
        count, min, max = 2, first == 0xE0 and 0xA0 or 0x80, first == 0xED and 0x9F or 0xBF
      elseif first >= 0xF0 and first <= 0xF4 then
        count, min, max = 3, first == 0xF0 and 0x90 or 0x80, first == 0xF4 and 0x8F or 0xBF
      else
        return false
      end

      local second = string.byte(value, i + 1) or 0
      if second < min or second > max then
        return false
      end

      for j = 2, count do
        local next_byte = string.byte(value, i + j) or 0
        if next_byte < 0x80 or next_byte > 0xBF then
          return false
        end
      end

      i = i + count + 1
    end
  end

  return true
end

local function capture_log_body(handle, headers, field)
  local content_type = string.lower(headers:get("content-type") or "")
  local media_type = string.match(content_type, "^%s*([^;%s]+)") or ""
  local encoding = string.lower(headers:get("content-encoding") or "identity")
  local is_text = string.match(media_type, "^text/") ~= nil
      or media_type == "application/json"
      or media_type == "application/xml"
      or media_type == "application/x-www-form-urlencoded"
      or string.match(media_type, "^application/[^/]+%+json$") ~= nil
      or string.match(media_type, "^application/[^/]+%+xml$") ~= nil

  -- Inspect chunks without buffering the HTTP stream. Reacquire metadata
  -- after yielding because Envoy invalidates previous Lua wrappers.
  local parts = {}
  local size = 0
  for chunk in handle:bodyChunks() do
    local length = chunk:length()
    if length > body_log_limit - size then
      handle:streamInfo():dynamicMetadata():set(body_log_namespace, field .. "_omitted", "too_large")
      return
    end

    if length > 0 then
      parts[#parts + 1] = chunk:getBytes(0, length)
      size = size + length
    end
  end

  if size > 0 then
    local data = table.concat(parts)
    local format = "utf8"
    if encoding ~= "identity" or not is_text or not utf8_text(data) then
      data = handle:base64Escape(data)
      format = "base64"
    end

    local metadata = handle:streamInfo():dynamicMetadata()
    metadata:set(body_log_namespace, field, data)
    metadata:set(body_log_namespace, field .. "_encoding", format)
  end
end

local function body_logging_enabled()
  return body_log_path == "*" or string.sub(body_log_path, 1, 1) == "/"
end

function envoy_on_request(handle)
  local headers = handle:headers()
  local target = headers:get(":path")
  local authority = headers:get(":authority")
  local scheme = headers:get(":scheme")
  if target ~= nil and authority ~= nil and scheme ~= nil then
    -- Read the client target before any route rewrites; keep the query intact.
    handle:streamInfo():dynamicMetadata():set(
      body_log_namespace,
      "client_url",
      scheme .. "://" .. authority .. target
    )
  end

  if not body_logging_enabled() then
    return
  end

  local path = string.match(target or "", "^[^?]*")
  if body_log_path ~= "*" and path ~= body_log_path then
    return
  end

  handle:streamInfo():dynamicMetadata():set(body_log_namespace, "selected", true)
  capture_log_body(handle, headers, "request_body")
end

function envoy_on_response(handle)
  if not body_logging_enabled() then
    return
  end

  local metadata = handle:streamInfo():dynamicMetadata():get(body_log_namespace)
  if metadata ~= nil and metadata["selected"] == true then
    capture_log_body(handle, handle:headers(), "response_body")
  end
end
