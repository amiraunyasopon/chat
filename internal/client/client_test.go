package client

import (
	"bufio"
	"errors"
	"strings"
	"testing"

	"chat/internal/protocol"
)

func TestReadProtocolLineLimit(t *testing.T) {
	tests := []struct {
		name    string
		line    string
		want    string
		wantErr bool
	}{
		{name: "160 ASCII characters", line: strings.Repeat("a", 160), want: strings.Repeat("a", 160)},
		{name: "161 ASCII characters", line: strings.Repeat("a", 161), wantErr: true},
		{name: "160 multibyte characters", line: strings.Repeat("界", 160), want: strings.Repeat("界", 160)},
		{name: "161 multibyte characters", line: strings.Repeat("界", 161), wantErr: true},
		{name: "160 four-byte characters", line: strings.Repeat("😀", 160), want: strings.Repeat("😀", 160)},
		{name: "161 four-byte characters", line: strings.Repeat("😀", 161), wantErr: true},
		{name: "CRLF line ending", line: strings.Repeat("a", 160) + "\r", want: strings.Repeat("a", 160)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readProtocolLine(bufio.NewReader(strings.NewReader(tt.line + "\n")))
			if tt.wantErr {
				if !errors.Is(err, errLineTooLong) {
					t.Fatalf("readProtocolLine() error = %v, want %v", err, errLineTooLong)
				}
				return
			}
			if err != nil {
				t.Fatalf("readProtocolLine() error = %v", err)
			}
			if got != tt.want {
				t.Fatalf("readProtocolLine() = %q, want %q", got, tt.want)
			}
			if len([]rune(got)) > protocol.MaxLineChars {
				t.Fatalf("readProtocolLine() returned %d characters, limit is %d", len([]rune(got)), protocol.MaxLineChars)
			}
		})
	}
}
