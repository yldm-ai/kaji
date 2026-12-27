package state

import (
	"slices"
	"strconv"
	"testing"
)

func TestDocumentPlaces(t *testing.T) {
	kept := []DocumentPlace{{"h:/w/old.pdf", 4}, {"h:/w/guide.pdf", 2}, {"h:/w/back.pdf", 9}}
	got := withDocumentPlaces(kept, map[string]int{"h:/w/guide.pdf": 7, "h:/w/back.pdf": 0})
	if want := []DocumentPlace{{"h:/w/guide.pdf", 7}, {"h:/w/old.pdf", 4}}; !slices.Equal(got, want) {
		t.Fatalf("places are %v, want the one read last in front and none for a first page: %v", got, want)
	}
	for i := range documentPlacesKept + 5 {
		got = withDocumentPlaces(got, map[string]int{"h:/w/" + strconv.Itoa(i): 1})
	}
	if len(got) != documentPlacesKept || got[0].File != "h:/w/204" {
		t.Fatalf("%d places kept, the first is %v", len(got), got[0])
	}
}
