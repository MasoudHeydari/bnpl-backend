package merchantpaymentlinkuc

// Customer payment-link checkout resolve/start/confirm lives in:
//   - ResolvePublic / LoadUsableByPublicToken (this package)
//   - checkoutsessionuc.CreateFromPaymentLink / GetPaymentLinkSession /
//     SelectPaymentLinkSelection / ConfirmPaymentLink
//   - paymentlinkrs HTTP under /api/v1/payment-links/{payment_link_token}/...
//
// Create already persists purchase_channel=payment_link on merchant_payment_links
// so checkout freezes the trusted channel from the link without client-supplied
// channel claims. ApplyPaymentSucceeded auto-completes payment_link sessions.
