// Package users is a tiny package whose tests are flaky on purpose.
package users

// registry is shared by every caller, which is what makes one of the tests
// depend on the order it runs in.
var registry []string

// Register adds a user.
func Register(name string) {
	registry = append(registry, name)
}

// Count returns how many users are registered.
func Count() int {
	return len(registry)
}

// IsAdult reports whether someone of the given age is an adult.
func IsAdult(age int) bool {
	return age >= 18
}
