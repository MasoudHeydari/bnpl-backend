// Package managedpolicyfixture builds an explicit, in-memory Dynamic Policy
// Runtime for unit tests.
//
// Production wiring requires a database-backed policymanagementuc.Runtime and
// never falls back to compiled catalogs. Tests that exercise policy-dependent
// paths inject this fixture instead: the compiled default terms are seeded as
// managed assignments up front, so the code under test still resolves policy
// through the Runtime. A fixture with nothing seeded behaves like an
// unconfigured deployment and fails closed.
package managedpolicyfixture
