package protocol

import (
	"strings"
	"testing"
)

func TestParseDMRequiresMessage(t *testing.T) {
	for _, args := range []string{"alice", "alice ", "alice   "} {
		if _, ok := ParseDM(args); ok {
			t.Errorf("ParseDM(%q) accepted a missing message", args)
		}
	}
}

func TestParseDM(t *testing.T) {
	dm, ok := ParseDM("alice hello there")
	if !ok {
		t.Fatal("ParseDM rejected a valid direct message")
	}
	if dm.To != "alice" || dm.Message != "hello there" {
		t.Fatalf("ParseDM returned %#v", dm)
	}
}

func TestParseHistory(t *testing.T) {
	tests := []struct {
		input    string
		want     int
		wantOkay bool
	}{
		{input: "", want: 20, wantOkay: true},
		{input: " 25 ", want: 25, wantOkay: true},
		{input: "100", want: 100, wantOkay: true},
		{input: "0"},
		{input: "101"},
		{input: "abc"},
		{input: "5 extra"},
	}
	for _, tt := range tests {
		got, ok := ParseHistory(tt.input)
		if got != tt.want || ok != tt.wantOkay {
			t.Errorf("ParseHistory(%q) = (%d, %t), want (%d, %t)", tt.input, got, ok, tt.want, tt.wantOkay)
		}
	}
}

func TestParseDMHistory(t *testing.T) {
	tests := []struct {
		input    string
		want     DMHistory
		wantOkay bool
	}{
		{input: "alice", want: DMHistory{Username: "alice", Limit: 20}, wantOkay: true},
		{input: "@bob 35", want: DMHistory{Username: "@bob", Limit: 35}, wantOkay: true},
		{input: ""},
		{input: "alice 0"},
		{input: "alice 101"},
		{input: "alice 5 extra"},
	}
	for _, tt := range tests {
		got, ok := ParseDMHistory(tt.input)
		if got != tt.want || ok != tt.wantOkay {
			t.Errorf("ParseDMHistory(%q) = (%#v, %t), want (%#v, %t)", tt.input, got, ok, tt.want, tt.wantOkay)
		}
	}
}

func FuzzParseCommand(f *testing.F) {
	for _, input := range []string{
		"",
		"   ",
		"PING",
		"mSg hello there",
		"  ECHO  hello  ",
		"PING\targ",
		"MSG café 🍵",
		strings.Repeat("x", 10_000),
	} {
		f.Add(input)
	}

	f.Fuzz(func(t *testing.T, input string) {
		command, ok := ParseCommand(input)
		if !ok {
			return
		}

		if command.Name == "" {
			t.Fatalf("ParseCommand(%q) returned an empty command name", input)
		}
		if command.Name != strings.ToUpper(command.Name) {
			t.Fatalf("ParseCommand(%q) returned non-uppercase name %q", input, command.Name)
		}
	})
}

func FuzzParseDM(f *testing.F) {
	for _, input := range []string{
		"",
		"alice",
		"alice        ",
		"alice hello there",
		"alice hello",
		"alice\thello",
		"mSg hello there",
		"alice café 🍵",
		"alice \x00",
		strings.Repeat("x", 10_000),
	} {
		f.Add(input)
	}
	f.Fuzz(func(t *testing.T, input string) {
		dm, ok := ParseDM(input)
		if !ok {
			return
		}

		if strings.TrimSpace(dm.To) == "" {
			t.Fatalf("ParseDM(%q) returned an empty recipient", input)
		}
		if strings.TrimSpace(dm.Message) == "" {
			t.Fatalf("ParseDM(%q) returned an empty message", input)
		}
	})
}
