// Package financialcommandexecutionrp stores durable exclusive execution state
// for Financial Core commands. Identity is inserted before network I/O; leases
// and generations fence concurrent workers. The store never infers financial
// success from a timeout or a missing local receipt.
package financialcommandexecutionrp
