package clientapi

import (
	"regexp"
	"time"
)

// SlotPattern describes the whole-minute UTC slot used in MCP and OpenAPI.
const SlotPattern = `^(20[0-9]{2}|21[0-9]{2}|2200)-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])T([01][0-9]|2[0-3]):[0-5][0-9]:00Z$`

var slotFormat = regexp.MustCompile(SlotPattern)

// ValidReservation accepts only the two synthetic venues and a real calendar date.
func ValidReservation(venue, slot string) bool {
	if (venue != "juniper" && venue != "willow") || !slotFormat.MatchString(slot) {
		return false
	}
	_, err := time.Parse(time.RFC3339, slot)
	return err == nil
}

// ValidProposal checks canonical UTC ordering. Only the registry decides
// freshness, including for an identical retry.
func ValidProposal(venue, slot, deadline string) bool {
	t, err := time.Parse(time.RFC3339, deadline)
	return err == nil && t.UTC().Format(time.RFC3339) == deadline &&
		ValidReservation(venue, slot) && deadline < slot
}
