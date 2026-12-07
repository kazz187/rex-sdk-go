package rex

import (
	"testing"
)

func TestParseEvent(t *testing.T) {
	// Lines as printed by `rex events --json` (rex 0.1.0-preview.21).
	lines := map[string]string{
		"status":   `{"type":"session_event","payload":{"session_id":"session:s","event":{"type":"block_event","payload":{"block_id":"block:b","creator_name":"com.superlogical.terminal","name":"program_status_changed","payload":{"id":"mig","record":{"id":"mig","state":"working","progress":40,"app":"sdk","effective_app":"sdk","msg":"Applying changes","updated_at":"2026-12-01T13:20:25.620692+09:00","owner":{"pid":69410,"name":"bash"}},"reason":"report"}}}}}`,
		"exited":   `{"type":"session_event","payload":{"session_id":"session:s","event":{"type":"block_event","payload":{"block_id":"block:b","creator_name":"com.superlogical.terminal","name":"child_exited","payload":{"exit_code":3,"error":"exit status 3"}}}}}`,
		"window":   `{"type":"session_event","payload":{"session_id":"session:s","event":{"type":"window_created","payload":{"window_id":"window:w","label":"Window 1"}}}}`,
		"created":  `{"type":"session_created","payload":{"session":{"session_id":"session:n","label":"work"}}}`,
		"joined":   `{"type":"client_joined","payload":{"client":{"client_id":"client:c","info":{"kind":"app","name":"Rex","label":"mac"},"connection_state":"connected"}}}`,
		"unknown":  `{"type":"session_event","payload":{"session_id":"session:s","event":{"type":"block_owner_changed","payload":{"block_id":"block:b","reason":"create"}}}}`,
		"unknownB": `{"type":"session_event","payload":{"session_id":"session:s","event":{"type":"block_event","payload":{"block_id":"block:b","creator_name":"com.example.thing","name":"poked","payload":{}}}}}`,
	}
	parse := func(k string) Event {
		e, err := ParseEvent([]byte(lines[k]))
		if err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		return e
	}

	st, ok := parse("status").(ProgramStatusChangedEvent)
	if !ok || st.SessionID != "session:s" || st.BlockID != "block:b" || st.Name != "terminal.program_status_changed" ||
		st.Status.State != StateWorking || *st.Status.Progress != 40 || st.Status.Message != "Applying changes" || st.Status.Owner.PID != 69410 {
		t.Errorf("status = %+v", st)
	}
	if ex, ok := parse("exited").(ProcessExitedEvent); !ok || ex.ExitCode != 3 || ex.BlockID != "block:b" {
		t.Errorf("exited = %+v", ex)
	}
	if w, ok := parse("window").(WindowCreatedEvent); !ok || w.WindowID != "window:w" || w.SessionID != "session:s" {
		t.Errorf("window = %+v", w)
	}
	if c, ok := parse("created").(SessionCreatedEvent); !ok || c.SessionID != "session:n" || c.Session.Label != "work" {
		t.Errorf("created = %+v", c)
	}
	if j, ok := parse("joined").(ClientJoinedEvent); !ok || j.Client.Info.Label != "mac" {
		t.Errorf("joined = %+v", j)
	}
	if u, ok := parse("unknown").(UnknownEvent); !ok || u.Name != "block_owner_changed" || u.BlockID != "block:b" {
		t.Errorf("unknown = %+v", u)
	}
	if u, ok := parse("unknownB").(UnknownEvent); !ok || u.Name != "com.example.thing.poked" {
		t.Errorf("unknown block event = %+v", u)
	}
}
