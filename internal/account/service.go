package account

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemoryKiB       = 64 * 1024
	argonIterations      = 3
	argonParallelism     = 2
	argonSaltLength      = 16
	argonKeyLength       = 32
	minPasswordRunes     = 8
	maxPasswordBytes     = 1024
	maxDisplayNameRunes  = 32
	maxStoredMemoryKiB   = 128 * 1024
	maxStoredIterations  = 10
	maxStoredParallelism = 8
)

type AccountService struct {
	repository Repository
}

var _ Service = (*AccountService)(nil)

func NewService(repository Repository) *AccountService {
	return &AccountService{repository: repository}
}

func (s *AccountService) Register(ctx context.Context, username, password string) (User, error) {
	normalizedUsername, err := NormalizeUsername(username)
	if err != nil {
		return User{}, err
	}
	if err := validatePassword(password); err != nil {
		return User{}, err
	}

	passwordHash, err := hashPassword(password)
	if err != nil {
		return User{}, fmt.Errorf("hash password: %w", err)
	}

	user, err := s.repository.Create(ctx, normalizedUsername, username, passwordHash)
	if err != nil {
		return User{}, err
	}
	return user, nil
}

func (s *AccountService) Login(ctx context.Context, username, password string) (User, error) {
	normalizedUsername, err := NormalizeUsername(username)
	if err != nil || validatePassword(password) != nil {
		return User{}, ErrInvalidCredentials
	}

	user, passwordHash, err := s.repository.FindByUsername(ctx, normalizedUsername)
	if errors.Is(err, ErrAccountNotFound) {
		if _, hashErr := hashPassword(password); hashErr != nil {
			return User{}, fmt.Errorf("hash password for missing account: %w", hashErr)
		}
		return User{}, ErrInvalidCredentials
	}
	if err != nil {
		return User{}, fmt.Errorf("load account for login: %w", err)
	}

	valid, err := verifyPassword(password, passwordHash)
	if err != nil {
		return User{}, fmt.Errorf("verify stored password hash: %w", err)
	}
	if !valid {
		return User{}, ErrInvalidCredentials
	}
	return user, nil
}

func (s *AccountService) UpdateDisplayName(ctx context.Context, userID UserID, displayName string) (User, error) {
	displayName, err := normalizeDisplayName(displayName)
	if err != nil {
		return User{}, err
	}

	user, err := s.repository.UpdateDisplayName(ctx, userID, displayName)
	if err != nil {
		return User{}, fmt.Errorf("update account display name: %w", err)
	}
	return user, nil
}

func validatePassword(password string) error {
	if !utf8.ValidString(password) ||
		utf8.RuneCountInString(password) < minPasswordRunes ||
		len(password) > maxPasswordBytes {
		return ErrInvalidPassword
	}
	return nil
}

func normalizeDisplayName(displayName string) (string, error) {
	displayName = strings.TrimSpace(displayName)
	if !utf8.ValidString(displayName) ||
		displayName == "" ||
		utf8.RuneCountInString(displayName) > maxDisplayNameRunes {
		return "", ErrInvalidDisplayName
	}
	for _, character := range displayName {
		if unicode.IsControl(character) {
			return "", ErrInvalidDisplayName
		}
	}
	return displayName, nil
}

func hashPassword(password string) ([]byte, error) {
	salt := make([]byte, argonSaltLength)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("generate password salt: %w", err)
	}

	hash := argon2.IDKey(
		[]byte(password),
		salt,
		argonIterations,
		argonMemoryKiB,
		argonParallelism,
		argonKeyLength,
	)
	encoded := fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argonMemoryKiB,
		argonIterations,
		argonParallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	)
	return []byte(encoded), nil
}

func verifyPassword(password string, encodedHash []byte) (bool, error) {
	parts := strings.Split(string(encodedHash), "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return false, errors.New("malformed Argon2id hash")
	}

	version, err := strconv.ParseUint(strings.TrimPrefix(parts[2], "v="), 10, 32)
	if err != nil || fmt.Sprintf("v=%d", version) != parts[2] || version != uint64(argon2.Version) {
		return false, errors.New("unsupported Argon2id version")
	}

	memory, iterations, parallelism, err := parseArgonParameters(parts[3])
	if err != nil {
		return false, err
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) != argonSaltLength {
		return false, errors.New("invalid Argon2id salt")
	}
	expectedHash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(expectedHash) != argonKeyLength {
		return false, errors.New("invalid Argon2id hash")
	}

	actualHash := argon2.IDKey(
		[]byte(password),
		salt,
		iterations,
		memory,
		parallelism,
		uint32(len(expectedHash)),
	)
	return subtle.ConstantTimeCompare(actualHash, expectedHash) == 1, nil
}

func parseArgonParameters(encoded string) (uint32, uint32, uint8, error) {
	parts := strings.Split(encoded, ",")
	if len(parts) != 3 {
		return 0, 0, 0, errors.New("malformed Argon2id parameters")
	}

	memory, err := parseArgonParameter(parts[0], "m=")
	if err != nil {
		return 0, 0, 0, err
	}
	iterations, err := parseArgonParameter(parts[1], "t=")
	if err != nil {
		return 0, 0, 0, err
	}
	parallelism, err := parseArgonParameter(parts[2], "p=")
	if err != nil {
		return 0, 0, 0, err
	}

	if memory < 8*parallelism ||
		memory > maxStoredMemoryKiB ||
		iterations == 0 ||
		iterations > maxStoredIterations ||
		parallelism == 0 ||
		parallelism > maxStoredParallelism {
		return 0, 0, 0, errors.New("Argon2id parameters are outside supported limits")
	}
	return memory, iterations, uint8(parallelism), nil
}

func parseArgonParameter(encoded, prefix string) (uint32, error) {
	if !strings.HasPrefix(encoded, prefix) {
		return 0, errors.New("malformed Argon2id parameter")
	}
	value := strings.TrimPrefix(encoded, prefix)
	parsed, err := strconv.ParseUint(value, 10, 32)
	if err != nil || strconv.FormatUint(parsed, 10) != value {
		return 0, errors.New("malformed Argon2id parameter")
	}
	return uint32(parsed), nil
}
