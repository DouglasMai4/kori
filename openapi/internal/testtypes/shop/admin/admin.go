// Package admin holds types whose names clash with those of the other testtypes packages.
package admin

type User struct {
	Store string `json:"store"`
}

type Page[T any] struct {
	Results []T `json:"results"`
}
