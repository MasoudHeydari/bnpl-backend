package serdser

// MapSlice projects a transport list without changing null versus empty-array
// semantics. A non-nil empty source maps to a non-nil empty result.
func MapSlice[T, U any](source []T, project func(T) U) []U {
	if source == nil {
		return nil
	}
	result := make([]U, len(source))
	for i, value := range source {
		result[i] = project(value)
	}
	return result
}

// MapOptional projects a nested transport value without inventing a value for nil.
func MapOptional[T, U any](source *T, project func(T) U) *U {
	if source == nil {
		return nil
	}
	result := project(*source)
	return &result
}
