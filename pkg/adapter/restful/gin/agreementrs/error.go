package agreementrs

import (
	"fmt"

	"github.com/parstis/bnpl-backend/pkg/core/cerr"
)

func errInvalid(field string) error {
	return fmt.Errorf("invalid %s", field)
}

func errAgreementNotFound() error {
	return cerr.ResourceNotFound(fmt.Errorf("agreement not found"))
}
