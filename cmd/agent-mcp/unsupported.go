//go:build (!linux && !darwin) || android || ios

package main

func run() bool { return false }
