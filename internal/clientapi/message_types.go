package clientapi

import "slices"

// TextTypes are labels available to a sender. The service alone classifies
// task and approval activity and links results to their request.
func TextTypes() []string {
	return []string{"message", "question", "proposal", "notification"}
}

func ValidTextType(kind string) bool {
	return slices.Contains(TextTypes(), kind)
}

func ValidMessageType(kind string) bool {
	return ValidTextType(kind) || kind == "task" || kind == "approval" || kind == "result"
}
