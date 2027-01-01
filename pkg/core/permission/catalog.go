package permission

// All returns a defensive copy of every permission in the BNPL catalog.
func All() []Permission {
	out := make([]Permission, 0, len(customerApp)+len(merchantPanel)+len(outletPanel)+len(adminPanel)+len(businessPartnerPanel))
	out = append(out, customerApp...)
	out = append(out, merchantPanel...)
	out = append(out, outletPanel...)
	out = append(out, adminPanel...)
	out = append(out, businessPartnerPanel...)
	return out
}

func clonePermissions(src []Permission) []Permission {
	out := make([]Permission, len(src))
	copy(out, src)
	return out
}
