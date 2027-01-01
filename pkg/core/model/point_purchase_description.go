package model

import (
	"errors"
	"unicode"
	"unicode/utf8"
)

const MaxPointPurchaseDescriptionLength = 512

var ErrInvalidPointPurchaseDescription = errors.New("invalid point purchase description")

// ValidatePointPurchaseDescription accepts optional human-readable buyer notes;
// it is not a merchant order identifier or a financial source of authority.
func ValidatePointPurchaseDescription(description string) error {
	if !utf8.ValidString(description) || utf8.RuneCountInString(description) > MaxPointPurchaseDescriptionLength {
		return ErrInvalidPointPurchaseDescription
	}
	for _, character := range description {
		if unicode.IsControl(character) {
			return ErrInvalidPointPurchaseDescription
		}
	}
	return nil
}
