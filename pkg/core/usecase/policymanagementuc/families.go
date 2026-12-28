package policymanagementuc

func (uc *UseCase) Families() []FamilyDescription {
	out := []FamilyDescription{}
	for _, f := range uc.registry.Families() {
		out = append(out, FamilyDescription{
			Code:             f.Code,
			SchemaVersion:    f.SchemaVersion,
			EvaluatorVersion: f.EvaluatorVersion,
			Schema:           f.Schema,
			Facts:            f.Fields,
			Scopes:           f.Scopes,
			ScopePrecedence:  append([]string(nil), f.ScopePrecedence...),
			Composition:      string(f.Composition),
		})
	}

	return out
}
