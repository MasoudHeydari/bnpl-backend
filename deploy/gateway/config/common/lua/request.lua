function envoy_on_request(request_handle)
  local headers = request_handle:headers()
  set_safe_access_log_path(request_handle, headers)
  forward_verified_principal(request_handle, headers)
end

function envoy_on_response(response_handle)
  set_response_log_status(response_handle)
end
