package merchant

import "errors"

// ErrBlocked indicates a conclusive contract or access error requiring correction.
var ErrBlocked = errors.New("merchant integration requires correction")

// ErrReferenceNotFound identifies a Merchant reference absent at the source.
var ErrReferenceNotFound = errors.New("merchant reference not found")

// ErrInvalidRequest indicates that a request should be corrected before retrying.
var ErrInvalidRequest = errors.New("invalid Merchant Reference request")

// ErrInvalidPageToken requires a new traversal starting at the first page.
var ErrInvalidPageToken = errors.New("invalid Merchant Reference page token")

// ErrWorkloadUnauthorized means the provider denied workload authentication or access.
var ErrWorkloadUnauthorized = errors.New("merchant Reference workload was not authorized")

// ErrContractingSubjectMismatch stops issuance without substituting a new party.
var ErrContractingSubjectMismatch = errors.New("merchant contracting subject mismatch")

// ErrLegalDataNotVerified is distinct from a temporary provider failure.
var ErrLegalDataNotVerified = errors.New("merchant legal evidence is not verified")

// ErrDependencyUnavailable is a technical failure, not commercial ineligibility.
var ErrDependencyUnavailable = errors.New("merchant Reference dependency unavailable")

// ErrProtocolFailure is a missing RPC, mismatched error status, or upstream protocol failure.
var ErrProtocolFailure = errors.New("merchant Reference protocol failure")

// ErrSalesChannelNotFound distinguishes an absent channel from an absent Merchant.
var ErrSalesChannelNotFound = errors.New("merchant sales channel not found")

// ErrSalesChannelRPCUnavailable indicates a provider without the new read RPC.
var ErrSalesChannelRPCUnavailable = errors.New("merchant sales channel RPC not implemented")

// ErrReferenceFactsUnknown indicates unknown facts rather than a negative grant.
var ErrReferenceFactsUnknown = errors.New("merchant reference facts unknown")

// ErrWorkloadUnauthenticated identifies missing or invalid workload authentication.
var ErrWorkloadUnauthenticated = errors.New("merchant workload authentication failed")

// ErrWorkloadPermissionDenied identifies an authenticated but unauthorized workload.
var ErrWorkloadPermissionDenied = errors.New("merchant workload missing permission")
