-- +goose Up
CREATE TABLE message_history (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sender_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    sender_display_name TEXT NOT NULL,
    recipient_id UUID REFERENCES users(id) ON DELETE CASCADE,
    room_name TEXT,
    body TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT message_history_target_check CHECK (
        (room_name IS NOT NULL AND room_name <> '' AND recipient_id IS NULL)
        OR (room_name IS NULL AND recipient_id IS NOT NULL)
    )
);

CREATE INDEX message_history_room_idx
    ON message_history (room_name, created_at DESC, id DESC)
    WHERE recipient_id IS NULL;

CREATE INDEX message_history_sender_recipient_idx
    ON message_history (sender_id, recipient_id, created_at DESC, id DESC)
    WHERE recipient_id IS NOT NULL;

CREATE INDEX message_history_recipient_sender_idx
    ON message_history (recipient_id, sender_id, created_at DESC, id DESC)
    WHERE recipient_id IS NOT NULL;

-- +goose Down
DROP TABLE message_history;
