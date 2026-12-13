package clientapi

import "testing"

func TestReservationFields(t *testing.T) {
	const slot = "2032-02-29T17:00:00Z"
	const due = "2032-02-29T16:59:59Z"
	for _, venue := range []string{"juniper", "willow"} {
		if !ValidReservation(venue, slot) || !ValidProposal(venue, slot, due) {
			t.Fatalf("valid %s proposal rejected", venue)
		}
	}
	for _, venue := range []string{"", "Juniper", "willow ", "other", "juniper\n"} {
		if ValidReservation(venue, slot) || ValidProposal(venue, slot, due) {
			t.Errorf("invalid venue %q accepted", venue)
		}
	}
	for _, bad := range []string{"", "1999-01-01T10:15:00Z", "2201-01-01T12:00:00Z", "2031-02-29T00:00:00Z",
		"2032-02-29T17:00:01Z", "2032-02-29T17:00:00.000Z", "2032-02-29T17:00:00+00:00", "2032-02-29T7:00:00Z"} {
		if ValidReservation("juniper", bad) || ValidProposal("juniper", bad, due) {
			t.Errorf("invalid slot %q accepted", bad)
		}
	}
	for _, bad := range []string{"", slot, "2032-03-01T00:00:00Z", "2032-02-29T16:59:59.0Z", "2032-02-29T16:59:59+00:00", "2032-02-30T16:00:00Z"} {
		if ValidProposal("willow", slot, bad) {
			t.Errorf("invalid deadline %q accepted", bad)
		}
	}
}
