// Package admin holds types whose names clash with those of the other testtypes packages.
package admin

type User struct {
	Role string `json:"role"`
}

type Page[T any] struct {
	Items []T `json:"items"`
}
