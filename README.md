# Chat Server

Chat Server is a Go application that provides a TLS-protected TCP chat server
and an HTTPS/WebSocket interface.

## What this project does

- Accept chat clients over a TLS TCP connection
- Broadcast messages to everyone in the current room
- Support nicknames, direct messages, rooms, and room member lists
- Persist default-room and direct-message history
- Provide a WebSocket endpoint for browser and WebSocket clients
- Provide a health check endpoint
- Persist accounts in PostgreSQL; unauthenticated connections are not admitted

## Tech stack

- Go
- TLS
- WebSocket
- PostgreSQL
- Redis Pub/Sub
- Docker
- Docker Compose

## Run locally

The server requires a TLS certificate, private key, reachable PostgreSQL
database, and Redis. With `server.crt` and `server.key` in the project root,
set `DATABASE_URL` and `REDIS_URL` and run the Goose migrations before starting
the server:

```bash
export DATABASE_URL='postgres://chat:YOUR_PASSWORD@localhost:5432/chat?sslmode=disable'
export REDIS_URL='redis://localhost:6379/0'
go run ./cmd/migrate
go run ./cmd/server
```

For a local Redis instance, `docker compose up -d redis` starts the Compose
Redis service, reachable at `redis://localhost:6379/0`.
Replace the example connection details with those for your local PostgreSQL
instance. For the Compose-managed database, use `docker compose up --build`;
Compose supplies the container-specific `DATABASE_URL` and runs migrations
before starting the chat service. It also supplies the internal Redis URL.

By default, the TLS chat server listens on port `8080`, and the
HTTPS/WebSocket server listens on port `8081`. The HTTPS/WebSocket server uses
the same certificate and private key as the TLS chat server. Clients must trust
the certificate, and its hostname must match the name used to connect.

## Run tests

```bash
go test ./...
```

The PostgreSQL repository integration tests use a separate Compose-managed
`chat_test` database and volume. Goose migrates it before the tests run, so
they do not use the development `chat` database:

```bash
docker compose --profile test run --build --rm account-integration
docker compose --profile test run --build --rm history-integration
```

The Redis Pub/Sub integration test starts a Compose-managed Redis service:

```bash
docker compose --profile test run --build --rm redis-integration
```

## Fuzz protocol parsing

The protocol parser has Go fuzz targets for commands and direct messages. Run
each target for 30 seconds with:

```bash
go test ./internal/protocol -fuzz=FuzzParseCommand -fuzztime=30s
go test ./internal/protocol -fuzz=FuzzParseDM -fuzztime=30s
```

## Rate limits

Each connection is limited to 5 commands per second with a burst of 10. When
that limit is exceeded, the server sends an error and disconnects the client.
Login attempts are limited to five per IP across both transports. After five
unsuccessful attempts, login from that IP is locked for 15 minutes; a
successful login clears the counter.
`MSG` and `DM` commands also have a separate limit of 1 message per second
with a burst of 5; excess messages are rejected with an error.

Connection attempts share a per-IP limit across the TCP and WebSocket
listeners: a burst of 5 attempts, refilling at 1 attempt every 10 seconds.
Excess TCP connections are closed; excess WebSocket attempts receive HTTP
`429 Too Many Requests`. IP entries are kept in process memory, expire after
10 minutes of inactivity, and are capped at 10,000 tracked addresses. Clients
behind the same public IP share its connection allowance.

## API quick examples

### Health check

```text
GET https://localhost:8081/healthz
```

### TLS TCP

From the repository root, connect to the TCP chat listener with OpenSSL:

```bash
openssl s_client \
  -connect localhost:8080 \
  -servername localhost \
  -verify_hostname localhost \
  -verify_return_error \
  -CAfile server.crt \
  -quiet
```

Once connected, register or log in before sending chat commands.

### WebSocket

With Node.js and npm installed, connect using `wscat`:

```bash
NODE_EXTRA_CA_CERTS=server.crt npx --yes wscat -c wss://localhost:8081/ws
```

`NODE_EXTRA_CA_CERTS` makes Node trust the local certificate for this
development connection. Register or log in before sending chat commands.

## Authentication

Every new connection must authenticate before it can use chat features. The
only commands available before login are:

```text
REGISTER <username> <password>
LOGIN <username> <password>
QUIT
```

Registration creates the account but does not log the client in; send `LOGIN`
afterward. Usernames are case-insensitive. Messages identify the sender as
`Display Name (@username)`, and DMs address the recipient by username.
`NICK <display name>` updates the account profile and persists across
connections. Display names are trimmed, limited to 32 Unicode code points,
and cannot contain control characters. An account can have only one active
connection. Passwords must be at least 8 Unicode characters and no more than
1024 bytes; they are stored as Argon2id hashes, not plaintext.

### Chat commands

Send newline-delimited commands over the TLS TCP connection or WebSocket.
Each command line is limited to 160 Unicode code points; longer lines are
rejected.

After connecting, authenticate first:

```text
REGISTER Alice correct-horse-battery-staple
LOGIN Alice correct-horse-battery-staple
```

For an existing account, send only `LOGIN`. Once authenticated, use:

- `PING`
- `ECHO <text>`
- `MSG <text>`
- `NICK <display name>`
- `DM <username> <text>`
- `HISTORY [limit]`
- `DMHISTORY <username> [limit]`
- `JOIN <room>`
- `LEAVE`
- `WHO`
- `ROOMS`
- `QUIT`

Default-room and DM messages are saved to PostgreSQL before they are delivered.
`HISTORY [limit]` retrieves the most recent messages from the default `lobby`
room (20 by default, up to 100) and is available only while the user is in
`lobby`. `DMHISTORY <username> [limit]` retrieves only the conversation
between the authenticated user and that account from any room; the username
may optionally start with `@`. Both commands return messages in chronological
order. The sender's display name is retained as it was when each message was
sent. Messages in non-default rooms are not persisted.
Each response starts with a history header, writes one standard
`Display Name (@username): text` line per message, and ends with
`* End of history`.

Each server instance uses the shared Redis Pub/Sub channel for live room and
DM fanout. A DM recipient is resolved through PostgreSQL, so it can be
connected to a different instance. PostgreSQL remains the durable history
store; Redis Pub/Sub is only the best-effort live relay, so a Redis outage can
delay or miss live delivery while the persisted message remains in history.
Registered recipients may receive DMs while offline by retrieving their
history after logging in. Account-connection uniqueness and presence lists
remain local to each server instance.

## Run with Docker

The image does not contain TLS credentials. The certificate and private key
must be mounted at runtime:

```bash
docker build -t chat-server .
docker run --rm \
  -p 8080:8080 \
  -p 8081:8081 \
  -v "$PWD/server.crt:/tls/server.crt:ro" \
  -v "$PWD/server.key:/tls/server.key:ro" \
  -e TLS_CERT_FILE=/tls/server.crt \
  -e TLS_KEY_FILE=/tls/server.key \
  -e DATABASE_URL='postgres://chat:YOUR_PASSWORD@host.docker.internal:5432/chat?sslmode=disable' \
  -e REDIS_URL=redis://host.docker.internal:6379/0 \
  chat-server
```

The server also accepts positional port arguments:

```bash
docker run --rm \
  -p 8080:8080 \
  -p 8081:8081 \
  -v "$PWD/server.crt:/tls/server.crt:ro" \
  -v "$PWD/server.key:/tls/server.key:ro" \
  -e DATABASE_URL='postgres://chat:YOUR_PASSWORD@host.docker.internal:5432/chat?sslmode=disable' \
  -e REDIS_URL=redis://host.docker.internal:6379/0 \
  chat-server 8080 8081
```

Replace `YOUR_PASSWORD` with the database password. `DATABASE_URL` and
`REDIS_URL` must point to services reachable from the container.

`CHAT_PORT` changes the TLS chat port, and `WS_PORT` changes the HTTP/WebSocket
port. The first and second positional arguments override those environment
variables. `TLS_CERT_FILE` and `TLS_KEY_FILE` default to `server.crt` and
`server.key`.

## Run with Docker Compose

Create a local environment file and replace the example database password:

```bash
cp .env.example .env
```

The Compose setup starts PostgreSQL with a persistent volume and Redis for
live fanout, waits for both services to become healthy, and runs the Goose
migration service before starting chat. PostgreSQL is not published to the
host; Redis is bound to the local host only. Goose applies migrations from
`migrations/`; applied migrations are not run again. `DATABASE_URL` is
provided to the migration service and chat container; the account service uses
the database for registration, login, profile updates, and message history.

```bash
docker compose up --build
```

After the first build, use `docker compose up` to start the existing image.
Run it in the background with `docker compose up -d`, and stop it with:

```bash
docker compose down
```

Docker Compose mounts `server.crt` and `server.key` read-only into the
container and publishes ports `8080` and `8081`. The database volume persists
between restarts; `docker compose down -v` removes it and deletes local
database data.
