// Package merchantparticipation defines the integration event BNPL publishes
// through the transactional outbox when a merchant participation request
// changes state.
//
// The event is an optional notification. Merchant Service acknowledgement is
// never required, and the event never carries commercial terms, agreements, or
// any signal that credit sales were activated: approving a participation
// request does not activate credit sales.
package merchantparticipation
