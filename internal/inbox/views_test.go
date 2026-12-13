package inbox

import (
	"slices"
	"testing"
)

func TestViews(t *testing.T) {
	want := []string{"all", "internal", "trusted", "requests", "replies", "notes", "system"}
	if !slices.Equal(Views(), want) {
		t.Errorf("unexpected views %q", Views())
	}
	for _, name := range want {
		if !ValidView(name) {
			t.Errorf("unrecognized view %q", name)
		}
	}
	for _, name := range []string{"", "All", "trusted ", "note", "reply", "pending", "request", "events"} {
		if ValidView(name) {
			t.Errorf("accepted %q", name)
		}
	}
}
