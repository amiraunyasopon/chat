package protocol

import (
	"strconv"
	"strings"

	"chat/internal/history"
)

const (
	MaxLineChars = 160
	MaxLineBytes = MaxLineChars * 4
)

type Command struct {
	Name string
	Args string
}

type DM struct {
	To      string
	Message string
}

type DMHistory struct {
	Username string
	Limit    int
}

func ParseCommand(message string) (Command, bool) {
	line := strings.TrimSpace(message)
	if line == "" {
		return Command{}, false
	}

	parts := strings.SplitN(line, " ", 2)
	cmd := Command{Name: strings.ToUpper(parts[0])}
	if len(parts) > 1 {
		cmd.Args = parts[1]
	}
	return cmd, true
}

func ParseDM(args string) (DM, bool) {
	line := strings.TrimSpace(args)
	if line == "" {
		return DM{}, false
	}

	parts := strings.SplitN(line, " ", 2)
	dm := DM{To: parts[0]}
	if len(parts) < 2 || strings.TrimSpace(parts[1]) == "" {
		return DM{}, false
	}
	if len(parts) > 1 {
		dm.Message = parts[1]
	}
	return dm, true
}

func ParseHistory(args string) (int, bool) {
	fields := strings.Fields(args)
	if len(fields) == 0 {
		return history.DefaultLimit, true
	}
	if len(fields) != 1 {
		return 0, false
	}
	return parseHistoryLimit(fields[0])
}

func ParseDMHistory(args string) (DMHistory, bool) {
	fields := strings.Fields(args)
	if len(fields) < 1 || len(fields) > 2 {
		return DMHistory{}, false
	}

	request := DMHistory{Username: fields[0], Limit: history.DefaultLimit}
	if len(fields) == 2 {
		limit, ok := parseHistoryLimit(fields[1])
		if !ok {
			return DMHistory{}, false
		}
		request.Limit = limit
	}
	return request, true
}

func parseHistoryLimit(value string) (int, bool) {
	limit, err := strconv.Atoi(value)
	if err != nil || limit < 1 || limit > history.MaxLimit {
		return 0, false
	}
	return limit, true
}
