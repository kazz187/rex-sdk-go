package rex

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestIntegration runs against a private Rex server that it starts with the
// rex CLI on PATH, so it never touches your sessions or init.lua. Enable it
// with REXSDK_INTEGRATION=1.
func TestIntegration(t *testing.T) {
	if os.Getenv("REXSDK_INTEGRATION") != "1" {
		t.Skip("set REXSDK_INTEGRATION=1 to run against a real rex")
	}
	dir, err := os.MkdirTemp("/tmp", "rexsdk") // short: socket paths are limited to ~100 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if _, err := Install(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "init.lua"), []byte(`require("rexsdk")`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sock := "unix://" + filepath.Join(dir, "s.sock")
	server := exec.Command("rex", "server", "run", "--listen", sock, "--state-dir", filepath.Join(dir, "state"),
		"--restore=false", "--config", filepath.Join(dir, "init.lua"))
	server.Env = cleanEnv()
	if testing.Verbose() {
		server.Stderr = os.Stderr
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		server.Process.Signal(syscall.SIGTERM)
		server.Wait()
	})
	os.Unsetenv("REX_SESSION") // so rex do doesn't pick up the session we run in
	os.Unsetenv("REX_BLOCK")

	c, err := NewClient(WithServer(sock))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for i := 0; ; i++ {
		if _, err := c.ListSessions(ctx); err == nil {
			break
		} else if i == 50 {
			t.Fatalf("server didn't start: %v", err)
		}
		time.Sleep(100 * time.Millisecond)
	}

	s, err := c.CreateSession(ctx, SessionOptions{Label: "it"})
	if err != nil {
		t.Fatal(err)
	}
	sid := s.SessionID

	t.Run("workspace", func(t *testing.T) {
		sp, err := c.Split(ctx, SplitOptions{SessionID: sid, AnchorID: s.BlockIDs[0], Direction: Vertical,
			Layout: Terminal(TerminalOptions{Command: []string{"sh", "-c", "echo hello-from-split; sleep 60"}, NoShell: true})})
		if err != nil {
			t.Fatal(err)
		}
		fl, err := c.OpenFloating(ctx, FloatingOptions{SessionID: sid, Layout: Terminal(TerminalOptions{Label: "float"})})
		if err != nil || fl.LayerID == "" {
			t.Fatalf("OpenFloating = %+v, %v", fl, err)
		}
		v, err := c.View(ctx, sid)
		if err != nil || len(v.Windows) != 1 || len(v.Windows[0].Layers) != 2 {
			t.Fatalf("View = %+v, %v", v, err)
		}
		var out string
		for i := 0; i < 50 && !strings.Contains(out, "hello-from-split"); i++ {
			time.Sleep(100 * time.Millisecond)
			out, _ = c.Capture(ctx, sid, sp.BlockIDs[0])
		}
		if !strings.Contains(out, "hello-from-split") {
			t.Errorf("Capture = %q", out)
		}
		if err := c.CloseBlock(ctx, sid, sp.BlockIDs[0]); err != nil {
			t.Error(err)
		}
		var e *Error
		if err := c.Call(ctx, "session.set_block_label", map[string]any{"session_id": sid, "lable": "x"}, nil); !errors.As(err, &e) || e.Code != "bad_request" {
			t.Errorf("bad call: %v", err)
		}
	})

	t.Run("eval", func(t *testing.T) {
		var n int
		if err := c.Eval(ctx, "return rex.args.n + 1", map[string]int{"n": 41}, &n); err != nil || n != 42 {
			t.Errorf("Eval = %d, %v", n, err)
		}
		if err := c.Eval(ctx, "error('boom', 0)", nil, nil); err == nil || !strings.Contains(err.Error(), "boom") {
			t.Errorf("Eval error = %v", err)
		}
	})

	t.Run("prompt", func(t *testing.T) {
		// No Rex app is connected to the private server, so prompts can't be
		// shown. This checks the module's round trip.
		_, err := c.Pick(ctx, PickOptions{Title: "x", Items: []PickItem{{ID: "a"}}})
		var pe *PromptError
		if !errors.As(err, &pe) || pe.Reason != "no_client" {
			t.Errorf("Pick = %v, want no_client", err)
		}
	})

	t.Run("events", func(t *testing.T) {
		sub, err := c.Subscribe(ctx, SubscribeOptions{SessionID: sid})
		if err != nil {
			t.Fatal(err)
		}
		defer sub.Close()
		time.Sleep(300 * time.Millisecond) // let rex events attach
		seq, _ := ProgramStatus{ID: "it", State: StateWorking, App: "rexsdk", Message: "testing", Progress: 30}.Sequence()
		w, err := c.NewWindow(ctx, WindowOptions{SessionID: sid, Background: true,
			Layout: Terminal(TerminalOptions{Command: []string{"/bin/sh", "-c", `printf '%s' "$1"; sleep 0.3; exit 7`, "sh", seq}, NoShell: true})})
		if err != nil {
			t.Fatal(err)
		}
		var gotStatus, gotExit bool
		timeout := time.After(10 * time.Second)
		for !gotStatus || !gotExit {
			select {
			case ev := <-sub.Events():
				switch e := ev.(type) {
				case ProgramStatusChangedEvent:
					gotStatus = e.BlockID == w.BlockIDs[0] && e.Status.Message == "testing" && *e.Status.Progress == 30
				case ProcessExitedEvent:
					gotExit = e.BlockID == w.BlockIDs[0] && e.ExitCode == 7
				}
			case <-timeout:
				t.Fatalf("status %v, exit %v", gotStatus, gotExit)
			}
		}
	})

	t.Run("action", func(t *testing.T) {
		// Rex runs this test binary to list the action and to run it; see
		// TestActionHelper.
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(dir, "action.json")
		writeConfig := func(lua string) {
			t.Helper()
			if err := os.WriteFile(filepath.Join(dir, "init.lua"), []byte(lua), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := c.Call(ctx, "server.config_reload", nil, nil); err != nil {
				t.Fatal(err)
			}
		}
		type keymap struct {
			Config   struct{ Hash string }
			Bindings []struct {
				Keys   []string
				Action string
			}
			Actions []struct{ Name, Title, Category string }
		}
		getKeymap := func() (km keymap) {
			t.Helper()
			if err := c.Call(ctx, "client.keymap", nil, &km); err != nil {
				t.Fatal(err)
			}
			return km
		}
		title := func(km keymap) string {
			for _, a := range km.Actions {
				if a.Name == "it_hello" {
					return a.Title + " / " + a.Category
				}
			}
			return ""
		}

		writeConfig(fmt.Sprintf("local rexsdk = require(\"rexsdk\")\nassert(rexsdk.app({ %s, \"-test.run=^TestActionHelper$\", %s }))\nassert(not rexsdk.app(\"/nonexistent/app\"))\n",
			luaString(exe), luaString(out)))
		km := getKeymap()
		if got := title(km); got != "IT: Hello / it" {
			t.Errorf("action = %q", got)
		}
		bound := false
		for _, b := range km.Bindings {
			bound = bound || b.Action == "it_hello"
		}
		if !bound {
			t.Error("key not bound")
		}

		if err := c.Invoke(ctx, "it_hello", map[string]any{"q": "x"}, nil); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		var r struct {
			Req      ActionRequest
			Sessions int
			Reason   string
			Rex      string
		}
		json.Unmarshal(data, &r)
		// The handler reached this server, and its prompt didn't deadlock
		// with the action that waits for it.
		if r.Req.Action != "it_hello" || r.Req.Origin != "api" || string(r.Req.Args) != `{"q":"x"}` || r.Sessions != 1 || r.Reason != "no_client" || r.Rex == "" {
			t.Errorf("handler saw %s", data)
		}

		err = c.Invoke(ctx, "it_hello", map[string]any{"fail": true}, nil)
		var e *Error
		if !errors.As(err, &e) || !strings.Contains(e.Message, "it: boom") {
			t.Errorf("failing handler: %v", err)
		}

		// The program changes its actions: a reload shows them, and changes
		// the configuration hash, so Rex apps fetch the keymap again.
		if err := os.WriteFile(out+".title", []byte("IT: Hello again"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := c.Call(ctx, "server.config_reload", nil, nil); err != nil {
			t.Fatal(err)
		}
		km2 := getKeymap()
		if got := title(km2); got != "IT: Hello again / it" {
			t.Errorf("after the change: action = %q", got)
		}
		if km2.Config.Hash == km.Config.Hash {
			t.Error("changing the actions didn't change the configuration hash")
		}

		writeConfig(`require("rexsdk")` + "\n")
		err = c.Invoke(ctx, "it_hello", nil, nil)
		if !errors.As(err, &e) || !strings.Contains(e.Message, "no action named") {
			t.Errorf("after removing the line: %v", err)
		}
	})

	if err := c.DestroySession(ctx, sid); err != nil {
		t.Error(err)
	}
}

// TestActionHelper is the program Rex runs for TestIntegration's action. It
// skips unless Rex started it.
func TestActionHelper(t *testing.T) {
	if os.Getenv(actionEnv) == "" && os.Getenv(describeEnv) == "" {
		t.Skip("run by TestIntegration")
	}
	out := flag.Arg(0)
	userCacheDir = func() (string, error) { return filepath.Dir(out), nil }
	title := "IT: Hello"
	if data, err := os.ReadFile(out + ".title"); err == nil {
		title = string(data)
	}
	c, err := NewClient()
	if err != nil {
		t.Fatal(err)
	}
	app := NewApp(c, "it")
	app.Action(Action{Name: "it_hello", Title: title, Key: "alt+cmd+f12", Handler: func(ctx context.Context, req ActionRequest) error {
		if string(req.Args) == `{"fail":true}` {
			return errors.New("boom")
		}
		ss, err := c.ListSessions(ctx)
		if err != nil {
			return err
		}
		_, err = c.Pick(ctx, PickOptions{Title: "x", Items: []PickItem{{ID: "a"}}})
		reason := fmt.Sprint(err)
		if pe := (*PromptError)(nil); errors.As(err, &pe) {
			reason = pe.Reason
		}
		data, _ := json.Marshal(map[string]any{"req": req, "sessions": len(ss), "reason": reason, "rex": os.Getenv(rexEnv)})
		return os.WriteFile(out, data, 0o644)
	}})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := app.HandleAction(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// cleanEnv drops the Rex variables of the terminal the tests run in.
func cleanEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "REX_") {
			env = append(env, kv)
		}
	}
	return env
}
