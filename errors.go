package rex

import (
	"errors"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// Error is a failed rex command. Code and Status are set when the server
// rejected a request, such as code bad_request with status 400.
type Error struct {
	Code     string // server error code, such as bad_request or method_not_found
	Status   int    // server status, such as 400
	ExitCode int    // the rex CLI's exit status
	Message  string // what rex printed, without its "Error: " prefix
}

func (e *Error) Error() string { return "rex: " + e.Message }

var statusRE = regexp.MustCompile(`\(status=(\d+) code=([A-Za-z_]+)\)\s*$`)

func newError(err error, stderr string) error {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return &Error{ExitCode: -1, Message: err.Error()}
	}
	msg := strings.TrimSpace(stderr)
	msg = strings.TrimPrefix(msg, "Error: ")
	if msg == "" {
		msg = err.Error()
	}
	e := &Error{ExitCode: exit.ExitCode(), Message: msg}
	if m := statusRE.FindStringSubmatch(msg); m != nil {
		e.Status, _ = strconv.Atoi(m[1])
		e.Code = m[2]
	}
	return e
}

// ErrCancelled is returned when the person closes a prompt without answering.
var ErrCancelled = errors.New("rex: prompt cancelled")

// ErrModuleNotInstalled is returned when the server doesn't have the rexsdk
// Lua module loaded. See Install.
var ErrModuleNotInstalled = errors.New(`rex: the rexsdk Lua module isn't loaded; run "rexsdk install", add require("rexsdk") to init.lua, and run "rex config reload"`)

// PromptError is a prompt that got no answer. Reason is one of Rex's reasons:
// cancelled, timeout, no_client, unsupported, busy, or failed. A cancelled
// prompt matches ErrCancelled with errors.Is.
type PromptError struct {
	Reason string
	Detail string
}

func (e *PromptError) Error() string {
	if e.Detail != "" {
		return "rex: prompt " + e.Reason + ": " + e.Detail
	}
	return "rex: prompt " + e.Reason
}

func (e *PromptError) Is(target error) bool {
	return target == ErrCancelled && e.Reason == "cancelled"
}
