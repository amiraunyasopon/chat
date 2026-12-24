package account

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type queryRowerStub struct {
	row  pgx.Row
	args []any
}

func (s *queryRowerStub) QueryRow(_ context.Context, _ string, args ...any) pgx.Row {
	s.args = args
	return s.row
}

type rowStub func(dest ...any) error

func (r rowStub) Scan(dest ...any) error {
	return r(dest...)
}

func TestPostgresRepositoryCreate(t *testing.T) {
	db := &queryRowerStub{
		row: rowStub(func(dest ...any) error {
			*dest[0].(*string) = "user-id"
			*dest[1].(*string) = "alice"
			*dest[2].(*string) = "Alice"
			return nil
		}),
	}
	repo := &PostgresRepository{db: db}

	user, err := repo.Create(context.Background(), "alice", "Alice", []byte("hash"))
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if user != (User{ID: "user-id", Username: "alice", DisplayName: "Alice"}) {
		t.Fatalf("Create() user = %#v", user)
	}
	if len(db.args) != 3 || db.args[0] != "alice" || db.args[1] != "Alice" {
		t.Fatalf("Create() query args = %#v", db.args)
	}
	if got, ok := db.args[2].([]byte); !ok || string(got) != "hash" {
		t.Fatalf("Create() password hash argument = %#v", db.args[2])
	}
}

func TestPostgresRepositoryCreateMapsConstraintErrors(t *testing.T) {
	tests := []struct {
		name      string
		pgErr     *pgconn.PgError
		wantError error
	}{
		{
			name:      "duplicate username",
			pgErr:     &pgconn.PgError{Code: "23505", ConstraintName: "users_username_unique"},
			wantError: ErrUsernameTaken,
		},
		{
			name:      "invalid username",
			pgErr:     &pgconn.PgError{Code: "23514", ConstraintName: "users_username_format"},
			wantError: ErrInvalidUsername,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &PostgresRepository{
				db: &queryRowerStub{row: rowStub(func(...any) error { return tt.pgErr })},
			}
			if _, err := repo.Create(context.Background(), "alice", "Alice", []byte("hash")); !errors.Is(err, tt.wantError) {
				t.Fatalf("Create() error = %v, want %v", err, tt.wantError)
			}
		})
	}
}

func TestPostgresRepositoryFindByUsername(t *testing.T) {
	db := &queryRowerStub{
		row: rowStub(func(dest ...any) error {
			*dest[0].(*string) = "user-id"
			*dest[1].(*string) = "alice"
			*dest[2].(*string) = "Alice"
			*dest[3].(*[]byte) = []byte("hash")
			return nil
		}),
	}
	repo := &PostgresRepository{db: db}

	user, hash, err := repo.FindByUsername(context.Background(), "alice")
	if err != nil {
		t.Fatalf("FindByUsername() error = %v", err)
	}
	if user != (User{ID: "user-id", Username: "alice", DisplayName: "Alice"}) {
		t.Fatalf("FindByUsername() user = %#v", user)
	}
	if string(hash) != "hash" {
		t.Fatalf("FindByUsername() hash = %q, want %q", hash, "hash")
	}
	if len(db.args) != 1 || db.args[0] != "alice" {
		t.Fatalf("FindByUsername() query args = %#v", db.args)
	}
}

func TestPostgresRepositoryFindByUsernameNotFound(t *testing.T) {
	repo := &PostgresRepository{
		db: &queryRowerStub{row: rowStub(func(...any) error { return pgx.ErrNoRows })},
	}

	if _, _, err := repo.FindByUsername(context.Background(), "missing"); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("FindByUsername() error = %v, want %v", err, ErrAccountNotFound)
	}
}

func TestPostgresRepositoryUpdateDisplayName(t *testing.T) {
	db := &queryRowerStub{
		row: rowStub(func(dest ...any) error {
			*dest[0].(*string) = "user-id"
			*dest[1].(*string) = "alice"
			*dest[2].(*string) = "Alice B"
			return nil
		}),
	}
	repo := &PostgresRepository{db: db}

	user, err := repo.UpdateDisplayName(context.Background(), "user-id", "Alice B")
	if err != nil {
		t.Fatalf("UpdateDisplayName() error = %v", err)
	}
	if user != (User{ID: "user-id", Username: "alice", DisplayName: "Alice B"}) {
		t.Fatalf("UpdateDisplayName() user = %#v", user)
	}
	if len(db.args) != 2 || db.args[0] != "user-id" || db.args[1] != "Alice B" {
		t.Fatalf("UpdateDisplayName() query args = %#v", db.args)
	}
}

func TestPostgresRepositoryUpdateDisplayNameNotFound(t *testing.T) {
	repo := &PostgresRepository{
		db: &queryRowerStub{row: rowStub(func(...any) error { return pgx.ErrNoRows })},
	}

	if _, err := repo.UpdateDisplayName(context.Background(), "missing-id", "Alice"); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("UpdateDisplayName() error = %v, want %v", err, ErrAccountNotFound)
	}
}
