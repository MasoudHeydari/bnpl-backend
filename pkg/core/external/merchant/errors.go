package merchant

import "errors"

// ErrBlocked indicates a conclusive contract or access error requiring correction.
var ErrBlocked = errors.New("merchant integration requires correction")

// ErrReferenceNotFound identifies a Merchant reference absent at the source.
var ErrReferenceNotFound = errors.New("merchant reference not found")
