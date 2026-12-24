package account

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

type serviceRepositoryStub struct {
	user            User
	passwordHash    []byte
	createdUsername string
	createdDisplay  string
	lookupUsername  string
	createErr       error
	findErr         error
	updateErr       error
	createCalls     int
	updateCalls     int
}

func (s *serviceRepositoryStub) Create(
	_ context.Context,
	normalizedUsername, displayName string,
	passwordHash []byte,
) (User, error) {
	s.createCalls++
	s.createdUsername = normalizedUsername
	s.createdDisplay = displayName
	s.passwordHash = append([]byte(nil), passwordHash...)
	if s.createErr != nil {
		return User{}, s.createErr
	}
	s.user = User{ID: "user-id", Username: normalizedUsername, DisplayName: displayName}
	return s.user, nil
}

func (s *serviceRepositoryStub) FindByUsername(_ context.Context, normalizedUsername string) (User, []byte, error) {
	s.lookupUsername = normalizedUsername
	return s.user, s.passwordHash, s.findErr
}

func (s *serviceRepositoryStub) UpdateDisplayName(_ context.Context, userID UserID, displayName string) (User, error) {
	s.updateCalls++
	if s.updateErr != nil {
		return User{}, s.updateErr
	}
	if s.user.ID != userID {
		return User{}, ErrAccountNotFound
	}
	s.user.DisplayName = displayName
	return s.user, nil
}

func TestAccountServiceRegisterAndLogin(t *testing.T) {
	repository := &serviceRepositoryStub{}
	service := NewService(repository)
	password := "correct horse battery staple"

	registered, err := service.Register(context.Background(), "Alice_7", password)
	if err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	if repository.createdUsername != "alice_7" || repository.createdDisplay != "Alice_7" {
		t.Fatalf("stored username/display name = %q/%q", repository.createdUsername, repository.createdDisplay)
	}
	if bytes.Equal(repository.passwordHash, []byte(password)) {
		t.Fatal("Register() stored the plaintext password")
	}
	if !bytes.HasPrefix(repository.passwordHash, []byte("$argon2id$v=19$")) {
		t.Fatalf("Register() stored an unexpected password hash format: %q", repository.passwordHash)
	}

	loggedIn, err := service.Login(context.Background(), "ALICE_7", password)
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if loggedIn != registered {
		t.Fatalf("Login() user = %#v, want %#v", loggedIn, registered)
	}
	if repository.lookupUsername != "alice_7" {
		t.Fatalf("Login() looked up username %q, want normalized username", repository.lookupUsername)
	}

	updated, err := service.UpdateDisplayName(context.Background(), registered.ID, "Alice Profile")
	if err != nil {
		t.Fatalf("UpdateDisplayName() error = %v", err)
	}
	if updated.DisplayName != "Alice Profile" {
		t.Fatalf("UpdateDisplayName() display name = %q", updated.DisplayName)
	}
	loggedIn, err = service.Login(context.Background(), "alice_7", password)
	if err != nil {
		t.Fatalf("Login() after profile update error = %v", err)
	}
	if loggedIn.DisplayName != "Alice Profile" {
		t.Fatalf("Login() display name = %q, want persisted profile", loggedIn.DisplayName)
	}

	if _, err := service.Login(context.Background(), "alice_7", "wrong password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login() with wrong password error = %v, want %v", err, ErrInvalidCredentials)
	}
}

func TestAccountServiceRegisterRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name     string
		username string
		password string
		wantErr  error
	}{
		{name: "invalid username", username: "alice bob", password: "password", wantErr: ErrInvalidUsername},
		{name: "empty password", username: "alice", password: "", wantErr: ErrInvalidPassword},
		{name: "short password", username: "alice", password: "short", wantErr: ErrInvalidPassword},
		{name: "short multibyte password", username: "alice", password: strings.Repeat("é", 7), wantErr: ErrInvalidPassword},
		{name: "invalid UTF-8 password", username: "alice", password: string([]byte{0xff}), wantErr: ErrInvalidPassword},
		{name: "password too long", username: "alice", password: strings.Repeat("x", maxPasswordBytes+1), wantErr: ErrInvalidPassword},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repository := &serviceRepositoryStub{}
			if _, err := NewService(repository).Register(context.Background(), tt.username, tt.password); !errors.Is(err, tt.wantErr) {
				t.Fatalf("Register() error = %v, want %v", err, tt.wantErr)
			}
			if repository.createCalls != 0 {
				t.Fatal("Register() called the repository for invalid input")
			}
		})
	}
}

func TestValidatePasswordCountsUnicodeCodePoints(t *testing.T) {
	if err := validatePassword(strings.Repeat("界", 8)); err != nil {
		t.Fatalf("validatePassword() rejected 8 Unicode characters: %v", err)
	}
	if err := validatePassword(strings.Repeat("界", 7)); !errors.Is(err, ErrInvalidPassword) {
		t.Fatalf("validatePassword() error for 7 Unicode characters = %v, want %v", err, ErrInvalidPassword)
	}
}

func TestAccountServiceUpdateDisplayName(t *testing.T) {
	repository := &serviceRepositoryStub{
		user: User{ID: "user-id", Username: "alice", DisplayName: "Alice"},
	}
	service := NewService(repository)

	user, err := service.UpdateDisplayName(context.Background(), "user-id", "  Alice Example  ")
	if err != nil {
		t.Fatalf("UpdateDisplayName() error = %v", err)
	}
	if user.DisplayName != "Alice Example" {
		t.Fatalf("UpdateDisplayName() display name = %q", user.DisplayName)
	}

	for _, displayName := range []string{
		"",
		strings.Repeat("x", maxDisplayNameRunes+1),
		"bad\nname",
		string([]byte{0xff}),
	} {
		if _, err := service.UpdateDisplayName(context.Background(), "user-id", displayName); !errors.Is(err, ErrInvalidDisplayName) {
			t.Errorf("UpdateDisplayName(%q) error = %v, want %v", displayName, err, ErrInvalidDisplayName)
		}
	}
	if repository.updateCalls != 1 {
		t.Fatalf("repository update calls = %d, want 1 valid update", repository.updateCalls)
	}
}

func TestAccountServiceRegisterPropagatesUsernameConflict(t *testing.T) {
	repository := &serviceRepositoryStub{createErr: ErrUsernameTaken}
	_, err := NewService(repository).Register(context.Background(), "alice", "password")
	if !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("Register() error = %v, want %v", err, ErrUsernameTaken)
	}
}

func TestAccountServiceLoginUsesGenericCredentialError(t *testing.T) {
	repository := &serviceRepositoryStub{findErr: ErrAccountNotFound}
	service := NewService(repository)

	if _, err := service.Login(context.Background(), "missing", "password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login() error = %v, want %v", err, ErrInvalidCredentials)
	}
	if _, err := service.Login(context.Background(), "bad username", "password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login() with invalid username error = %v, want %v", err, ErrInvalidCredentials)
	}
}

func TestAccountServiceLoginRejectsMalformedStoredHash(t *testing.T) {
	repository := &serviceRepositoryStub{
		user:         User{ID: "user-id", Username: "alice", DisplayName: "Alice"},
		passwordHash: []byte("not-an-argon-hash"),
	}
	_, err := NewService(repository).Login(context.Background(), "alice", "password")
	if err == nil || errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("Login() error = %v, want an internal hash-format error", err)
	}
}
