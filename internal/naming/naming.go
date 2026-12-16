// Package naming maps names to what a filesystem can carry.
package naming

import "strings"

// Sanitize maps name to one path element of lowercase letters, digits
// and dashes. Different names may map to the same element.
func Sanitize(name string) string {
	mapped := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			return r
		case r >= 'A' && r <= 'Z':
			return r + ('a' - 'A')
		default:
			return '-'
		}
	}, name)
	return strings.Trim(mapped, "-")
}
