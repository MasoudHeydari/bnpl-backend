package merchantcommercialtermsrs

import (
	"errors"
	"fmt"
	"net/http"
)

func malformedCommand(op string, err error) error {
	// Preserve the safe typed limit error so the common binder returns HTTP 413.
	// JSON decode errors may echo a caller-supplied key or value; do not log them.
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		return fmt.Errorf("%s: command exceeds size limit: %w", op, limit)
	}

	return fmt.Errorf("%s: malformed command JSON", op)
}
