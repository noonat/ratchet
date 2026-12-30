// Package nfc puts text in Unicode's Normalization Form C. It is the only
// package that imports golang.org/x/text (ENG-4).
package nfc

import "golang.org/x/text/unicode/norm"

// String returns s with each character that can be written in more than one way
// written as its composed form.
func String(s string) string {
	return norm.NFC.String(s)
}
