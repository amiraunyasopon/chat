package account

import (
	"errors"
	"testing"
)

func TestNormalizeUsername(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{input: "alice", want: "alice"},
		{input: "Alice_7", want: "alice_7"},
		{input: "A", want: "a"},
	}

	for _, tt := range tests {
		got, err := NormalizeUsername(tt.input)
		if err != nil {
			t.Errorf("NormalizeUsername(%q) error = %v", tt.input, err)
			continue
		}
		if got != tt.want {
			t.Errorf("NormalizeUsername(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestNormalizeUsernameRejectsInvalidCharacters(t *testing.T) {
	for _, input := range []string{"", " ", "alice bob", "alice\tbob", "alice\n", "alice-bob", "café"} {
		if _, err := NormalizeUsername(input); !errors.Is(err, ErrInvalidUsername) {
			t.Errorf("NormalizeUsername(%q) error = %v, want %v", input, err, ErrInvalidUsername)
		}
	}
}
