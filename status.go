package rex

import (
	"encoding/base64"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// State is a Program Status state.
type State string

const (
	StateIdle    State = "idle"    // waiting for the user's next instruction
	StateWorking State = "working" // running; may carry Progress
	StateDone    State = "done"    // finished; the user hasn't seen the result yet
	StateBlocked State = "blocked" // can't continue until the user acts; see Kind
	StateError   State = "error"   // failed and stopped
)

// BlockedKind says what a blocked program waits for.
type BlockedKind string

const (
	KindPermission BlockedKind = "permission"
	KindQuestion   BlockedKind = "question"
	KindAuth       BlockedKind = "auth"
)

// ProgramStatus is a report for the Program Status Protocol (OSC 7501), which
// Rex shows in tab headers and the session picker. Each report replaces its
// record whole, so repeat App and Title in every report.
type ProgramStatus struct {
	// ID names the record; empty is the program's own (root) record. A slash
	// makes a child, such as "build/test", which "clear" removes with its parent.
	ID       string
	State    State
	Kind     BlockedKind // with StateBlocked only
	Progress int         // 1-100 with StateWorking or StateBlocked; 0 means no percentage
	App      string      // stable program identifier such as "terraform"
	Title    string      // short label for the record
	Message  string      // one line: what it's doing, waiting for, or finished
}

var (
	statusIDRE  = regexp.MustCompile(`^[A-Za-z0-9_.+-]{1,32}(/[A-Za-z0-9_.+-]{1,32}){0,7}$`)
	statusAppRE = regexp.MustCompile(`^[A-Za-z0-9_.+-]{1,32}$`)
)

// Sequence returns the escape sequence for the report. Control characters in
// Title and Message become spaces, and both are cut to the protocol's limits.
func (s ProgramStatus) Sequence() (string, error) {
	switch s.State {
	case StateIdle, StateWorking, StateDone, StateBlocked, StateError:
	default:
		return "", fmt.Errorf("rex: invalid program status state %q", s.State)
	}
	pairs := []string{"state=" + string(s.State)}
	if s.ID != "" {
		if !statusIDRE.MatchString(s.ID) || len(s.ID) > 128 {
			return "", fmt.Errorf("rex: invalid program status id %q", s.ID)
		}
		pairs = append(pairs, "id="+s.ID)
	}
	if s.Kind != "" && s.State == StateBlocked {
		pairs = append(pairs, "kind="+string(s.Kind))
	}
	if s.Progress > 0 && (s.State == StateWorking || s.State == StateBlocked) {
		pairs = append(pairs, "progress="+strconv.Itoa(min(s.Progress, 100)))
	}
	if s.App != "" {
		if !statusAppRE.MatchString(s.App) {
			return "", fmt.Errorf("rex: invalid program status app %q", s.App)
		}
		pairs = append(pairs, "app="+s.App)
	}
	if s.Title != "" {
		pairs = append(pairs, "title="+encodeText(s.Title, 192))
	}
	if s.Message != "" {
		pairs = append(pairs, "msg="+encodeText(s.Message, 2048))
	}
	return "\x1b]7501;" + strings.Join(pairs, ":") + "\x1b\\", nil
}

// ClearStatusSequence returns the sequence that removes the record id and its
// children. An empty id removes every record of the terminal.
func ClearStatusSequence(id string) (string, error) {
	if id == "" {
		return "\x1b]7501;state=clear\x1b\\", nil
	}
	if !statusIDRE.MatchString(id) || len(id) > 128 {
		return "", fmt.Errorf("rex: invalid program status id %q", id)
	}
	return "\x1b]7501;state=clear:id=" + id + "\x1b\\", nil
}

func encodeText(s string, maxBytes int) string {
	s = strings.ToValidUTF8(s, "�")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	if len(s) > maxBytes {
		s = s[:maxBytes]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return base64.StdEncoding.EncodeToString([]byte(s))
}

// StatusReporter writes Program Status reports to a terminal, usually
// os.Stdout. It is safe for concurrent use, but it can't stop other writers,
// such as a TUI's renderer, from interleaving with it. In a TUI, send
// ProgramStatus.Sequence through the framework instead.
type StatusReporter struct {
	mu sync.Mutex
	w  io.Writer
}

func NewStatusReporter(w io.Writer) *StatusReporter { return &StatusReporter{w: w} }

// Report writes a report.
func (r *StatusReporter) Report(s ProgramStatus) error {
	seq, err := s.Sequence()
	if err != nil {
		return err
	}
	return r.write(seq)
}

// Clear removes the record id and its children; empty id removes them all.
func (r *StatusReporter) Clear(id string) error {
	seq, err := ClearStatusSequence(id)
	if err != nil {
		return err
	}
	return r.write(seq)
}

func (r *StatusReporter) write(seq string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, err := io.WriteString(r.w, seq)
	return err
}
