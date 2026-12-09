package auth

import "testing"

func TestCodeFromInputAcceptsGroupedCodes(t *testing.T) {
	for input, want := range map[string]string{
		"ABCD2345":                        "ABCD2345",
		"abcd2345":                        "ABCD2345",
		"ABCD·2345":                       "ABCD2345",
		" abcd-2345 ":                     "ABCD2345",
		"ABCD 2345":                       "ABCD2345",
		"https://host.example/p/ABCD2345": "ABCD2345",
		"ABCD·23456":                      "",
		"hello":                           "",
	} {
		if got := codeFromInput(input); got != want {
			t.Errorf("codeFromInput(%q) = %q, want %q", input, got, want)
		}
	}
}
