// Package inbox defines the terminal inbox vocabulary shared by clients and the registry.
package inbox

import "slices"

func Views() []string {
	return []string{"all", "internal", "trusted", "requests", "replies", "notes", "system"}
}

func ValidView(name string) bool {
	return slices.Contains(Views(), name)
}
