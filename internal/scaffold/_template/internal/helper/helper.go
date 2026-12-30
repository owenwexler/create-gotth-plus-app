package helper

// Ternary returns vTrue when cond holds and vFalse otherwise. Both values are evaluated either way.
func Ternary[T any](cond bool, vTrue, vFalse T) T {
	if cond {
		return vTrue
	}
	return vFalse
}

// Count returns how many items of slice pass test.
func Count[T any](slice []T, test func(T) bool) int {
	count := 0
	for _, item := range slice {
		if test(item) {
			count++
		}
	}
	return count
}
