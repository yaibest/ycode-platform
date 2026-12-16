//go:build !unix

package server

func sameOwner(tmp, path string) {}
