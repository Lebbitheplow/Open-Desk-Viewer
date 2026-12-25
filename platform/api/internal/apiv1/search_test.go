package apiv1

import (
	"reflect"
	"testing"
)

func TestSearchTerms(t *testing.T) {
	cases := []struct {
		name string
		q    string
		want []searchTerm
	}{
		{"blank", "   ", []searchTerm{}},
		{"words", "Acme  smith", []searchTerm{{pattern: "%Acme%"}, {pattern: "%smith%"}}},
		{"phone as spoken", "(555) 010-0142", []searchTerm{
			{pattern: "%(555)%", digits: "%555%"},
			{pattern: "%010-0142%", digits: "%0100142%"},
		}},
		{"too short to be a phone number", "12", []searchTerm{{pattern: "%12%"}}},
		{"wildcards are literal", `50%_\`, []searchTerm{{pattern: `%50\%\_\\%`}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := searchTerms(tc.q); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("searchTerms(%q) = %#v, want %#v", tc.q, got, tc.want)
			}
		})
	}
	if got := len(searchTerms("a b c d e f g h i j k")); got != maxSearchTerms {
		t.Errorf("a long query produced %d terms, want the cap of %d", got, maxSearchTerms)
	}
}
