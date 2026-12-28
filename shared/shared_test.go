package shared_test

import (
	"testing"

	"github.com/jakopako/event-api/shared"
)

func TestRemoveDiacritics(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{"ásgeir", "ásgeir", "asgeir"},
		{"café", "café", "cafe"},
		{"naïve", "naïve", "naive"},
		{"Müller", "Müller", "Muller"},
		{"São Paulo", "São Paulo", "Sao Paulo"},
		{"hello", "hello", "hello"},
		{"résumé", "résumé", "resume"},
		{"Björk", "Björk", "Bjork"},
		{"François", "François", "Francois"},
		{"Åland", "Åland", "Aland"},
		{"empty string", "", ""},
		{"no diacritics", "no diacritics", "no diacritics"},
		{"special chars", "123!@#", "123!@#"},
		{"decomposed accent", "cafe\u0301", "cafe"},
		{"multiple combining marks", "a\u0301\u0308", "a"},
		{"non-Latin", "東京", "東京"},
		{"characters without decomposition", "ø ł ß", "ø ł ß"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := shared.RemoveDiacritics(tt.input)
			if result != tt.expected {
				t.Errorf("RemoveDiacritics(%q) = %q; want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestNormalizeForSearch(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{"sharp s is folded to ss", "Großstadtgeflüster", "Grossstadtgefluster"},
		{"capital sharp s is folded to SS", "GROẞSTADT", "GROSSSTADT"},
		{"only sharp s", "Straße", "Strasse"},
		{"sharp s mixed with diacritics", "Süß", "Suss"},
		{"diacritics are still removed", "Café", "Cafe"},
		{"text without sharp s is unchanged", "Berlin", "Berlin"},
		{"empty string", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shared.NormalizeForSearch(tt.input); got != tt.expected {
				t.Errorf("NormalizeForSearch(%q) = %q; want %q", tt.input, got, tt.expected)
			}
		})
	}
}
