// Package service holds the business logic: no HTTP and no SQL.
package service

import "strings"

// GreetingService is the business logic of the example app's greeting. Constructors return the struct; the
// package that uses a service declares the interface it needs (see greeter in internal/factory/example.go).
type GreetingService struct{}

// NewGreetingService creates a new GreetingService.
func NewGreetingService() *GreetingService {
	return &GreetingService{}
}

// Greet returns "Hello <name>!", or "Hello!" when there is nobody to greet yet.
func (s *GreetingService) Greet(name string) string {
	name = strings.TrimSpace(name)

	if name == "" {
		return "Hello!"
	}

	return "Hello " + name + "!"
}
