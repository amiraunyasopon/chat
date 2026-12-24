package history

import (
	"context"
	"errors"
	"fmt"

	"chat/internal/account"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type database interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, arguments ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, arguments ...any) pgx.Row
}

type PostgresRepository struct {
	db database
}

var _ Repository = (*PostgresRepository)(nil)

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{db: pool}
}

func (r *PostgresRepository) SaveRoomMessage(ctx context.Context, sender account.User, text string) error {
	_, err := r.db.Exec(ctx, `
		INSERT INTO message_history (sender_id, sender_display_name, room_name, body)
		VALUES ($1::uuid, $2, $3, $4)
	`, string(sender.ID), sender.DisplayName, DefaultRoomName, text)
	if err != nil {
		return fmt.Errorf("save room message: %w", err)
	}
	return nil
}

func (r *PostgresRepository) SaveDirectMessage(
	ctx context.Context,
	sender account.User,
	recipientUsername, text string,
) (account.User, error) {
	normalizedUsername, err := account.NormalizeUsername(recipientUsername)
	if err != nil {
		return account.User{}, err
	}

	var recipientID string
	var recipient account.User
	err = r.db.QueryRow(ctx, `
		SELECT id::text, username, display_name
		FROM users
		WHERE username = $1
	`, normalizedUsername).Scan(&recipientID, &recipient.Username, &recipient.DisplayName)
	if errors.Is(err, pgx.ErrNoRows) {
		return account.User{}, ErrParticipantNotFound
	}
	if err != nil {
		return account.User{}, fmt.Errorf("find direct message recipient: %w", err)
	}
	recipient.ID = account.UserID(recipientID)

	_, err = r.db.Exec(ctx, `
		INSERT INTO message_history (
			sender_id, sender_display_name, recipient_id, body
		)
		VALUES ($1::uuid, $2, $3::uuid, $4)
	`, string(sender.ID), sender.DisplayName, string(recipient.ID), text)
	if err != nil {
		return account.User{}, fmt.Errorf("save direct message: %w", err)
	}
	return recipient, nil
}

func (r *PostgresRepository) DefaultRoomHistory(ctx context.Context, limit int) ([]Message, error) {
	if err := validateLimit(limit); err != nil {
		return nil, err
	}

	return r.queryHistory(ctx, `
		SELECT sender.username, recent.sender_display_name, recent.body
		FROM (
			SELECT id, sender_id, sender_display_name, body, created_at
			FROM message_history
			WHERE room_name = $2
			ORDER BY created_at DESC, id DESC
			LIMIT $1
		) AS recent
		JOIN users AS sender ON sender.id = recent.sender_id
		ORDER BY recent.created_at, recent.id
	`, limit, DefaultRoomName)
}

func (r *PostgresRepository) DirectHistory(
	ctx context.Context,
	requesterID account.UserID,
	username string,
	limit int,
) ([]Message, error) {
	if err := validateLimit(limit); err != nil {
		return nil, err
	}
	normalizedUsername, err := account.NormalizeUsername(username)
	if err != nil {
		return nil, err
	}

	var participantID string
	err = r.db.QueryRow(ctx, `
		SELECT id::text
		FROM users
		WHERE username = $1
	`, normalizedUsername).Scan(&participantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrParticipantNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find history participant: %w", err)
	}

	return r.queryHistory(ctx, `
		SELECT sender.username, recent.sender_display_name, recent.body
		FROM (
			SELECT id, sender_id, sender_display_name, body, created_at
			FROM message_history
			WHERE recipient_id IS NOT NULL
			  AND (
				(sender_id = $1::uuid AND recipient_id = $2::uuid)
				OR (sender_id = $2::uuid AND recipient_id = $1::uuid)
			  )
			ORDER BY created_at DESC, id DESC
			LIMIT $3
		) AS recent
		JOIN users AS sender ON sender.id = recent.sender_id
		ORDER BY recent.created_at, recent.id
	`, string(requesterID), participantID, limit)
}

func (r *PostgresRepository) queryHistory(
	ctx context.Context,
	query string,
	arguments ...any,
) ([]Message, error) {
	rows, err := r.db.Query(ctx, query, arguments...)
	if err != nil {
		return nil, fmt.Errorf("read message history: %w", err)
	}
	defer rows.Close()

	messages := make([]Message, 0)
	for rows.Next() {
		var message Message
		if err := rows.Scan(&message.SenderUsername, &message.SenderDisplayName, &message.Text); err != nil {
			return nil, fmt.Errorf("scan message history: %w", err)
		}
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read message history: %w", err)
	}
	return messages, nil
}

func validateLimit(limit int) error {
	if limit < 1 || limit > MaxLimit {
		return ErrInvalidLimit
	}
	return nil
}
