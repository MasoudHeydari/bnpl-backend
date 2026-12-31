package checkoutsessionrs

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

func errAuthenticatedOutletMismatch(op string) error {
	return cerr.NewPublic(
		cerr.CodeForbidden,
		"error.outlet_does_not_match_authenticated_terminal",
		fmt.Errorf("%s: body outlet_id does not match authenticated outlet", op),
		cerr.Details{Fields: []string{"external_outlet_id"}},
	)
}
