package tabgate

import (
	"errors"
	"fmt"
)

var (
	ErrNoAgentAvailable     = errors.New("no agent available")
	ErrLeaseLost            = errors.New("agent lease lost")
	ErrAgentDisconnected    = errors.New("agent disconnected")
	ErrCommandTimeout       = errors.New("command timeout")
	ErrInvalidArgument      = errors.New("invalid argument")
	ErrTabNotFound          = errors.New("tab not found")
	ErrUnsupportedPage      = errors.New("unsupported page")
	ErrInvalidSelector      = errors.New("invalid selector")
	ErrSelectorTimeout      = errors.New("selector timeout")
	ErrSelectorNotUnique    = errors.New("selector not unique")
	ErrElementNotActionable = errors.New("element not actionable")
	ErrDebuggerUnavailable  = errors.New("debugger unavailable")
	ErrResponseTooLarge     = errors.New("response too large")
	ErrNavigationFailed     = errors.New("navigation failed")
)

type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e.Message == "" {
		return e.Code
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error {
	switch e.Code {
	case "no_agent_available":
		return ErrNoAgentAvailable
	case "lease_lost":
		return ErrLeaseLost
	case "agent_disconnected":
		return ErrAgentDisconnected
	case "command_timeout":
		return ErrCommandTimeout
	case "invalid_argument":
		return ErrInvalidArgument
	case "tab_not_found":
		return ErrTabNotFound
	case "unsupported_page":
		return ErrUnsupportedPage
	case "invalid_selector":
		return ErrInvalidSelector
	case "selector_timeout":
		return ErrSelectorTimeout
	case "selector_not_unique":
		return ErrSelectorNotUnique
	case "element_not_actionable":
		return ErrElementNotActionable
	case "debugger_unavailable":
		return ErrDebuggerUnavailable
	case "response_too_large":
		return ErrResponseTooLarge
	case "navigation_failed":
		return ErrNavigationFailed
	default:
		return nil
	}
}
