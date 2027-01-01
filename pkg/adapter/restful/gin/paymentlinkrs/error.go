package paymentlinkrs

import "github.com/parstis/bnpl-backend/pkg/core/cerr"

func errInvalidSessionToken(cause error) error {
	return cerr.NewPublic(cerr.CodeInvalidArgument, "error.checkout_session_id_invalid", cause, cerr.Details{Fields: []string{"checkout_session_token"}})
}
