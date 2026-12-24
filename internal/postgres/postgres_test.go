package postgres

import (
	"context"
	"errors"
	"testing"
)

func TestOpenRequiresDatabaseURL(t *testing.T) {
	_, err := Open(context.Background(), " ")
	if !errors.Is(err, ErrDatabaseURLRequired) {
		t.Fatalf("Open() error = %v, want %v", err, ErrDatabaseURLRequired)
	}
}
