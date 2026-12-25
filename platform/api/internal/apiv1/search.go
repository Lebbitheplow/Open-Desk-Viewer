package apiv1

import (
	"fmt"
	"strings"
	"unicode"
)

// Finding a device from what a caller says.
//
// The person on the phone gives a company, their own name, a number or a
// street, usually more than one and never in a set order. So the query is split
// into words, every word has to match, and each may match any field: "smith
// acme" and "acme smith" both find Smith's machine at Acme.

// maxSearchTerms bounds the query a single request can build.
const maxSearchTerms = 8

// minPhoneDigits is where a run of digits is long enough to be part of a
// telephone number rather than a coincidence.
const minPhoneDigits = 3

type searchTerm struct {
	// pattern is an ILIKE pattern matching the word anywhere.
	pattern string
	// digits is a LIKE pattern over a number stripped to its digits, and is
	// empty when the word could not be part of one.
	digits string
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func searchTerms(q string) []searchTerm {
	words := strings.Fields(q)
	if len(words) > maxSearchTerms {
		words = words[:maxSearchTerms]
	}
	terms := make([]searchTerm, 0, len(words))
	for _, word := range words {
		term := searchTerm{pattern: "%" + likeEscaper.Replace(word) + "%"}
		if digits := phoneDigits(word); len(digits) >= minPhoneDigits {
			term.digits = "%" + digits + "%"
		}
		terms = append(terms, term)
	}
	return terms
}

// phoneDigits returns the digits of a word made only of what people write in a
// telephone number, so "(555)" and "555-0142" both match however the number was
// typed into the customer record.
func phoneDigits(word string) string {
	var digits strings.Builder
	for _, r := range word {
		switch {
		case r >= '0' && r <= '9':
			digits.WriteRune(r)
		case strings.ContainsRune("+-().", r):
		default:
			return ""
		}
	}
	return digits.String()
}

func anyColumn(n int, columns ...string) string {
	clauses := make([]string, len(columns))
	for i, column := range columns {
		clauses[i] = fmt.Sprintf("%s ILIKE $%d", column, n)
	}
	return "(" + strings.Join(clauses, " OR ") + ")"
}

var customerSearchColumns = []string{
	"c.name", "c.code", "c.external_id", "c.contact_name", "c.contact_email", "c.contact_phone", "c.address",
}

func deviceSearchClause(n int) string {
	return anyColumn(n, append([]string{
		"d.name", "d.hostname", "d.serial_number", "d.rustdesk_id",
		"l.name", "l.address", "l.external_id",
	}, customerSearchColumns...)...)
}

func customerSearchClause(n int) string { return anyColumn(n, customerSearchColumns...) }

func phoneSearchClause(n int) string {
	return fmt.Sprintf(`regexp_replace(c.contact_phone, '\D', '', 'g') LIKE $%d`, n)
}

// cleanText trims a free-text field and refuses what no form produces: control
// characters, and more than the column holds.
func cleanText(field, value string, limit int) (string, error) {
	value = strings.TrimSpace(value)
	if len([]rune(value)) > limit {
		return "", fmt.Errorf("%s may be at most %d characters", field, limit)
	}
	for _, r := range value {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return "", fmt.Errorf("%s contains characters that are not allowed", field)
		}
	}
	return value, nil
}
