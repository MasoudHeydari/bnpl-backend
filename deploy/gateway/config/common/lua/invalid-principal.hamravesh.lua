local function reject_invalid_principal(
  request_handle,
  reason
)
  request_handle:logWarn(
    "Rejecting verified JWT with invalid principal contract: "
      .. reason
  )

  request_handle:respond(
    {
      [":status"] = "401",
      ["content-type"] = "application/json"
    },
    '{"code":"auth.invalid_token","message":"Authenticated principal claims are invalid.","status_code":401}'
  )
end

-- Customer credit APIs resolve the BNPL customer through
-- Customer Reference Service using the authenticated mobile.
-- Header name stays in the x-auth-* family (gateway-injected
-- principal claim), not a client-supplied customer_* field.
