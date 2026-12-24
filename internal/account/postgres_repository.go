package account

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type queryRower interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type PostgresRepository struct {
	db queryRower
}

var _ Repository = (*PostgresRepository)(nil)

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{db: pool}
}

func (r *PostgresRepository) Create(
	ctx context.Context,
	normalizedUsername, displayName string,
	passwordHash []byte,
) (User, error) {
	var id string
	var user User
	err := r.db.QueryRow(ctx, `
		INSERT INTO users (username, display_name, password_hash)
		VALUES ($1, $2, $3)
		RETURNING id::text, username, display_name
	`, normalizedUsername, displayName, passwordHash).Scan(
		&id,
		&user.Username,
		&user.DisplayName,
	)
	if err != nil {
		return User{}, mapCreateError(err)
	}

	user.ID = UserID(id)
	return user, nil
}

func (r *PostgresRepository) FindByUsername(
	ctx context.Context,
	normalizedUsername string,
) (User, []byte, error) {
	var id string
	var user User
	var passwordHash []byte
	err := r.db.QueryRow(ctx, `
		SELECT id::text, username, display_name, password_hash
		FROM users
		WHERE username = $1
	`, normalizedUsername).Scan(
		&id,
		&user.Username,
		&user.DisplayName,
		&passwordHash,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, nil, ErrAccountNotFound
	}
	if err != nil {
		return User{}, nil, fmt.Errorf("find account by username: %w", err)
	}

	user.ID = UserID(id)
	return user, passwordHash, nil
}

func (r *PostgresRepository) UpdateDisplayName(
	ctx context.Context,
	userID UserID,
	displayName string,
) (User, error) {
	var id string
	var user User
	err := r.db.QueryRow(ctx, `
		UPDATE users
		SET display_name = $2, updated_at = CURRENT_TIMESTAMP
		WHERE id = $1::uuid
		RETURNING id::text, username, display_name
	`, string(userID), displayName).Scan(
		&id,
		&user.Username,
		&user.DisplayName,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrAccountNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("update account display name: %w", err)
	}

	user.ID = UserID(id)
	return user, nil
}

func mapCreateError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch {
		case pgErr.Code == "23505" && pgErr.ConstraintName == "users_username_unique":
			return ErrUsernameTaken
		case pgErr.Code == "23514" && pgErr.ConstraintName == "users_username_format":
			return ErrInvalidUsername
		}
	}
	return fmt.Errorf("create account: %w", err)
}
