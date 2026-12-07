package rex

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The test binary doubles as a fake rex CLI when REXSDK_FAKE_REX is set, so
// unit tests run without Rex. REXSDK_FAKE_LOG receives each call's arguments
// and stdin, and REXSDK_FAKE_PROMPT is the rexsdk_prompt result.
func TestMain(m *testing.M) {
	if os.Getenv("REXSDK_FAKE_REX") == "1" {
		os.Exit(fakeRex(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func fakeClient(t *testing.T) *Client {
	t.Helper()
	t.Setenv("REXSDK_FAKE_REX", "1")
	t.Setenv("REXSDK_FAKE_LOG", filepath.Join(t.TempDir(), "log"))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewClient(WithBinary(exe), WithServer("fake"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

type fakeCall struct {
	Args  []string
	Stdin string
}

func fakeCalls(t *testing.T) []fakeCall {
	t.Helper()
	data, _ := os.ReadFile(os.Getenv("REXSDK_FAKE_LOG"))
	var calls []fakeCall
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var c fakeCall
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, c)
	}
	return calls
}

func fakeRex(args []string) int {
	var stdin []byte
	if len(args) > 0 && args[len(args)-1] == "-" || contains(args, "--args", "-") {
		stdin, _ = io.ReadAll(os.Stdin)
	}
	if f, err := os.OpenFile(os.Getenv("REXSDK_FAKE_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		line, _ := json.Marshal(fakeCall{Args: args, Stdin: string(stdin)})
		f.Write(append(line, '\n'))
		f.Close()
	}
	// Drop the global options the SDK adds.
	for len(args) > 0 && (args[0] == "-S" || args[0] == "--timeout") {
		args = args[2:]
	}
	cmd := strings.Join(args, " ")
	switch {
	case strings.HasPrefix(cmd, "api call session.list"):
		fmt.Println(`{"sessions":[{"session_id":"session:1","label":"work"}]}`)
	case strings.HasPrefix(cmd, "api call client.list"):
		fmt.Println(`{"clients":[]}`)
	case strings.HasPrefix(cmd, "api call fail.bad_request"):
		fmt.Fprintln(os.Stderr, `Error: stream response "control-1" failed: input: validating: block_id is required (status=400 code=bad_request)`)
		return 1
	case strings.HasPrefix(cmd, "api call echo"):
		fmt.Printf(`{"got":%s}`+"\n", stdin)
	case strings.HasPrefix(cmd, "do rexsdk_prompt"):
		p := os.Getenv("REXSDK_FAKE_PROMPT")
		if p == "" {
			fmt.Fprintln(os.Stderr, `Error: no action named "rexsdk_prompt". Run "rex actions" to list them.`)
			return 1
		}
		fmt.Println(p)
	case strings.HasPrefix(cmd, "events --json"):
		fmt.Println(`{"type":"session_created","payload":{"session":{"session_id":"session:2","label":"new"}}}`)
		fmt.Println(`{"type":"session_event","payload":{"session_id":"session:2","event":{"type":"block_closed","payload":{"block_id":"block:9"}}}}`)
		time.Sleep(time.Hour)
	default:
		fmt.Fprintf(os.Stderr, "Error: fake rex: unexpected command %q\n", cmd)
		return 1
	}
	return 0
}

// contains reports whether args holds flag, followed by value when value
// isn't empty.
func contains(args []string, flag, value string) bool {
	for i, a := range args {
		if a == flag && (value == "" || i+1 < len(args) && args[i+1] == value) {
			return true
		}
	}
	return false
}
