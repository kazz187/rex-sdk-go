package rex

import (
	"encoding/json"
	"strings"
	"time"
)

// Event is something that happened in Rex. Use a type switch on the concrete
// types below; events the SDK doesn't know arrive as UnknownEvent.
type Event interface {
	Info() EventInfo
}

// EventInfo is what every event carries.
type EventInfo struct {
	// Name is the event's name as Lua's rex.on knows it, such as
	// block_closed, session_created, or terminal.child_exited.
	Name      string
	SessionID string // empty for most server events
	BlockID   string // set for block events and block_created/block_closed
	Payload   json.RawMessage
}

func (i EventInfo) Info() EventInfo      { return i }
func (i *EventInfo) setInfo(e EventInfo) { *i = e }

// UnknownEvent is an event without a type of its own. Its fields are in Payload.
type UnknownEvent struct{ EventInfo }

// Session events.
type (
	BlockCreatedEvent struct {
		EventInfo `json:"-"`
	}
	BlockClosedEvent struct {
		EventInfo `json:"-"`
	}
	WindowCreatedEvent struct {
		EventInfo `json:"-"`
		WindowID  string `json:"window_id"`
		Label     string `json:"label"`
	}
	WindowClosedEvent struct {
		EventInfo `json:"-"`
		WindowID  string `json:"window_id"`
	}
	ActiveWindowChangedEvent struct {
		EventInfo `json:"-"`
		WindowID  string `json:"window_id"`
	}
	// SessionViewChangedEvent follows almost every layout change. Call View
	// for the new layout.
	SessionViewChangedEvent struct {
		EventInfo `json:"-"`
		Revision  int64 `json:"revision"`
	}
	SessionLabelChangedEvent struct {
		EventInfo `json:"-"`
		Label     string `json:"label"`
	}
	// ClientConnectedEvent is a client attaching to a session.
	ClientConnectedEvent struct {
		EventInfo `json:"-"`
		ClientID  string `json:"client_id"`
	}
	ClientDisconnectedEvent struct {
		EventInfo `json:"-"`
		ClientID  string `json:"client_id"`
	}
)

// Terminal events.
type (
	// ProcessExitedEvent is the terminal's own program exiting, usually its
	// shell, not each command run in that shell.
	ProcessExitedEvent struct {
		EventInfo `json:"-"`
		ExitCode  int    `json:"exit_code"`
		Error     string `json:"error"`
	}
	// ProcessChangedEvent is a change of the terminal's foreground process.
	ProcessChangedEvent struct {
		EventInfo  `json:"-"`
		Foreground *Process `json:"foreground"` // nil when there is none
	}
	PwdChangedEvent struct {
		EventInfo `json:"-"`
		Pwd       string `json:"pwd"` // a file:// URL
	}
	TitleChangedEvent struct {
		EventInfo `json:"-"`
		Title     string `json:"title"`
	}
	BellEvent struct {
		EventInfo `json:"-"`
	}
	DesktopNotificationEvent struct {
		EventInfo `json:"-"`
		Title     string `json:"title"`
		Body      string `json:"body"`
	}
	ProgramStatusChangedEvent struct {
		EventInfo `json:"-"`
		ID        string              `json:"id"`
		Status    ProgramStatusRecord `json:"record"`
		Reason    string              `json:"reason"`
	}
	ProgramStatusRemovedEvent struct {
		EventInfo `json:"-"`
		IDs       []string `json:"ids"`
		Reason    string   `json:"reason"`
	}
)

// Server events.
type (
	SessionCreatedEvent struct {
		EventInfo `json:"-"`
		Session   Session `json:"session"`
	}
	SessionDestroyedEvent struct {
		EventInfo `json:"-"`
	}
	// ClientJoinedEvent is a client connecting to the server. Only
	// subscriptions to the whole server receive it.
	ClientJoinedEvent struct {
		EventInfo `json:"-"`
		Client    ClientInfo `json:"client"`
	}
	ClientLeftEvent struct {
		EventInfo `json:"-"`
		ClientID  string `json:"client_id"`
	}
)

// Process is a process running in a terminal.
type Process struct {
	PID  int    `json:"pid"`
	Name string `json:"name"`
	Path string `json:"path"`
	Cwd  string `json:"cwd"`
}

// ProgramStatusRecord is a status a program reported with OSC 7501.
type ProgramStatusRecord struct {
	ID           string    `json:"id"`
	State        State     `json:"state"`
	Kind         string    `json:"kind"`
	Progress     *int      `json:"progress"` // nil when indeterminate
	App          string    `json:"app"`
	EffectiveApp string    `json:"effective_app"` // App, or the one inherited from a parent record
	Title        string    `json:"title"`
	Message      string    `json:"msg"`
	UpdatedAt    time.Time `json:"updated_at"`
	Owner        *Process  `json:"owner"`
}

// ClientInfo describes a client connected to the server.
type ClientInfo struct {
	ClientID string `json:"client_id"`
	Info     struct {
		Kind     string `json:"kind"` // app, cli, ...
		Name     string `json:"name"`
		Platform string `json:"platform"`
		Version  string `json:"version"`
		Label    string `json:"label"`
	} `json:"info"`
	ConnectedAt     time.Time `json:"connected_at"`
	ConnectionState string    `json:"connection_state"`
}

type eventPtr[T any] interface {
	*T
	Event
	setInfo(EventInfo)
}

func as[T any, P eventPtr[T]](info EventInfo) (Event, error) {
	var v T
	if len(info.Payload) > 0 {
		if err := json.Unmarshal(info.Payload, &v); err != nil {
			return nil, err
		}
	}
	P(&v).setInfo(info)
	return any(v).(Event), nil // T embeds EventInfo, so it is an Event
}

var decoders = map[string]func(EventInfo) (Event, error){
	"block_created":         as[BlockCreatedEvent],
	"block_closed":          as[BlockClosedEvent],
	"window_created":        as[WindowCreatedEvent],
	"window_closed":         as[WindowClosedEvent],
	"active_window_changed": as[ActiveWindowChangedEvent],
	"session_view_changed":  as[SessionViewChangedEvent],
	"session_label_changed": as[SessionLabelChangedEvent],
	"client_connected":      as[ClientConnectedEvent],
	"client_disconnected":   as[ClientDisconnectedEvent],

	"terminal.child_exited":           as[ProcessExitedEvent],
	"terminal.process_changed":        as[ProcessChangedEvent],
	"terminal.pwd_changed":            as[PwdChangedEvent],
	"terminal.title_changed":          as[TitleChangedEvent],
	"terminal.bell":                   as[BellEvent],
	"terminal.desktop_notification":   as[DesktopNotificationEvent],
	"terminal.program_status_changed": as[ProgramStatusChangedEvent],
	"terminal.program_status_removed": as[ProgramStatusRemovedEvent],

	"session_created":   as[SessionCreatedEvent],
	"session_destroyed": as[SessionDestroyedEvent],
	"client_joined":     as[ClientJoinedEvent],
	"client_left":       as[ClientLeftEvent],
}

type wireEvent struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

// ParseEvent decodes one line of `rex events --json`.
func ParseEvent(line []byte) (Event, error) {
	var w wireEvent
	if err := json.Unmarshal(line, &w); err != nil {
		return nil, err
	}
	info := EventInfo{Name: w.Type, Payload: w.Payload}
	if w.Type == "session_event" {
		var s struct {
			SessionID string    `json:"session_id"`
			Event     wireEvent `json:"event"`
		}
		if err := json.Unmarshal(w.Payload, &s); err != nil {
			return nil, err
		}
		info = EventInfo{Name: s.Event.Type, SessionID: s.SessionID, Payload: s.Event.Payload}
		if s.Event.Type == "block_event" {
			var b struct {
				BlockID     string          `json:"block_id"`
				CreatorName string          `json:"creator_name"`
				Name        string          `json:"name"`
				Payload     json.RawMessage `json:"payload"`
			}
			if err := json.Unmarshal(s.Event.Payload, &b); err != nil {
				return nil, err
			}
			creator := strings.TrimPrefix(b.CreatorName, "com.superlogical.")
			info = EventInfo{Name: creator + "." + b.Name, SessionID: s.SessionID, BlockID: b.BlockID, Payload: b.Payload}
		}
	}
	var ids struct {
		SessionID string `json:"session_id"`
		BlockID   string `json:"block_id"`
		Session   struct {
			SessionID string `json:"session_id"`
		} `json:"session"`
	}
	if json.Unmarshal(info.Payload, &ids) == nil {
		info.SessionID = firstNonEmpty(info.SessionID, ids.SessionID, ids.Session.SessionID)
		info.BlockID = firstNonEmpty(info.BlockID, ids.BlockID)
	}
	if dec, ok := decoders[info.Name]; ok {
		return dec(info)
	}
	return UnknownEvent{info}, nil
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}
