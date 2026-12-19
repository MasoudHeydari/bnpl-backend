package dynamicpolicy

// MaxCandidatesPerPartition is the hard upper bound on simultaneously overlapping
// managed assignments for one Family + Scope + Subject. Activation and reorder
// must enforce this under the family fence; runtime fails closed rather than
// truncating when a partition already exceeds it.
const MaxCandidatesPerPartition = 1000
