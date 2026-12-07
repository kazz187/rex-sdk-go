package rex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCall(t *testing.T) {
	c := fakeClient(t)
	ss, err := c.ListSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := []Session{{ID: "session:1", Label: "work"}}; !reflect.DeepEqual(ss, want) {
		t.Errorf("ListSessions = %+v, want %+v", ss, want)
	}

	var out struct{ Got map[string]any }
	if err := c.Call(context.Background(), "echo", map[string]any{"a": "b; rm -rf /"}, &out); err != nil {
		t.Fatal(err)
	}
	if out.Got["a"] != "b; rm -rf /" {
		t.Errorf("echoed %v", out.Got)
	}
	calls := fakeCalls(t)
	if got := calls[len(calls)-1].Args; !reflect.DeepEqual(got, []string{"-S", "fake", "api", "call", "echo", "-"}) {
		t.Errorf("args = %q", got)
	}
}

func TestCallError(t *testing.T) {
	c := fakeClient(t)
	err := c.Call(context.Background(), "fail.bad_request", nil, nil)
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want *Error", err)
	}
	if e.Code != "bad_request" || e.Status != 400 || e.ExitCode != 1 {
		t.Errorf("err = %+v", e)
	}
}

func TestCallContextDeadline(t *testing.T) {
	c := fakeClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := c.ListSessions(ctx); err != nil {
		t.Fatal(err)
	}
	if args := fakeCalls(t)[0].Args; !contains(args, "--timeout", "30s") {
		t.Errorf("args = %q, want --timeout 30s", args)
	}
}

func TestPick(t *testing.T) {
	c := fakeClient(t)
	items := []PickItem{{ID: "a", Title: "A"}, {ID: "b", Title: "B", Subtitle: "bee"}}

	t.Setenv("REXSDK_FAKE_PROMPT", `{"value":"b"}`)
	it, err := c.Pick(context.Background(), PickOptions{Title: "Choose", Items: items, Timeout: time.Minute})
	if err != nil || it != items[1] {
		t.Fatalf("Pick = %+v, %v", it, err)
	}
	var req struct {
		Kind string
		Spec map[string]any
	}
	if err := json.Unmarshal([]byte(fakeCalls(t)[0].Stdin), &req); err != nil {
		t.Fatal(err)
	}
	if req.Kind != "pick" || req.Spec["title"] != "Choose" || req.Spec["timeout"] != 60.0 || len(req.Spec["items"].([]any)) != 2 {
		t.Errorf("request = %+v", req)
	}

	t.Setenv("REXSDK_FAKE_PROMPT", `{"value":{"text":"typed"}}`)
	if it, err := c.Pick(context.Background(), PickOptions{Title: "x", Items: items, AllowOther: true}); err != nil || it != (PickItem{Title: "typed"}) {
		t.Errorf("Pick other = %+v, %v", it, err)
	}

	t.Setenv("REXSDK_FAKE_PROMPT", `{"reason":"cancelled"}`)
	if _, err := c.Pick(context.Background(), PickOptions{Title: "x", Items: items}); !errors.Is(err, ErrCancelled) {
		t.Errorf("cancelled: err = %v", err)
	}

	t.Setenv("REXSDK_FAKE_PROMPT", `{"reason":"no_client"}`)
	_, err = c.Pick(context.Background(), PickOptions{Title: "x", Items: items})
	var pe *PromptError
	if !errors.As(err, &pe) || pe.Reason != "no_client" || errors.Is(err, ErrCancelled) {
		t.Errorf("no_client: err = %v", err)
	}

	t.Setenv("REXSDK_FAKE_PROMPT", `{"value":["a","b"]}`)
	if got, err := c.PickMany(context.Background(), PickOptions{Title: "x", Items: items}); err != nil || len(got) != 2 {
		t.Errorf("PickMany = %+v, %v", got, err)
	}
	t.Setenv("REXSDK_FAKE_PROMPT", `{"value":{}}`)
	if got, err := c.PickMany(context.Background(), PickOptions{Title: "x", Items: items}); err != nil || len(got) != 0 {
		t.Errorf("PickMany none = %+v, %v", got, err)
	}

	t.Setenv("REXSDK_FAKE_PROMPT", "")
	if _, err := c.Pick(context.Background(), PickOptions{Title: "x", Items: items}); !errors.Is(err, ErrModuleNotInstalled) {
		t.Errorf("not installed: err = %v", err)
	}
}

func TestInputConfirm(t *testing.T) {
	c := fakeClient(t)
	t.Setenv("REXSDK_FAKE_PROMPT", `{"value":"  hi "}`)
	if s, err := c.Input(context.Background(), InputOptions{Title: "Name"}); err != nil || s != "  hi " {
		t.Errorf("Input = %q, %v", s, err)
	}
	t.Setenv("REXSDK_FAKE_PROMPT", `{"value":"yes"}`)
	if ok, err := c.Confirm(context.Background(), ConfirmOptions{Title: "Sure?"}); err != nil || !ok {
		t.Errorf("Confirm yes = %v, %v", ok, err)
	}
	t.Setenv("REXSDK_FAKE_PROMPT", `{"reason":"cancelled"}`)
	if ok, err := c.Confirm(context.Background(), ConfirmOptions{Title: "Sure?"}); err != nil || ok {
		t.Errorf("Confirm cancelled = %v, %v", ok, err)
	}
}

func TestSubscribe(t *testing.T) {
	c := fakeClient(t)
	ctx, cancel := context.WithCancel(context.Background())
	sub, err := c.Subscribe(ctx, SubscribeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := (<-sub.Events()).(SessionCreatedEvent); !ok || e.SessionID != "session:2" {
		t.Errorf("first event = %#v", e)
	}
	if e, ok := (<-sub.Events()).(BlockClosedEvent); !ok || e.BlockID != "block:9" {
		t.Errorf("second event = %#v", e)
	}
	cancel()
	for range sub.Events() {
	}
	if !errors.Is(sub.Err(), context.Canceled) {
		t.Errorf("Err = %v", sub.Err())
	}
}

func TestDescribe(t *testing.T) {
	dir := t.TempDir()
	userCacheDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { userCacheDir = os.UserCacheDir })
	h := func(context.Context, ActionRequest) error { return nil }
	app := NewApp(nil, "test")
	app.Action(Action{Name: "hello", Title: "Hello", Key: "alt+cmd+h", Handler: h})
	app.Action(Action{Name: "bye", Title: "Bye ]] ]=]", Category: "Other", Handler: h})

	describe := func() (string, string) {
		t.Helper()
		t.Setenv(describeEnv, "1")
		var ok bool
		var err error
		out := captureStdout(t, func() { ok, err = app.HandleAction(context.Background()) })
		if !ok || err != nil {
			t.Fatalf("HandleAction = %v, %v", ok, err)
		}
		if _, set := os.LookupEnv(describeEnv); set {
			t.Error("the describe request stays in the environment")
		}
		path, found := strings.CutPrefix(strings.TrimSpace(out), moduleMarker)
		if !found {
			t.Fatalf("output = %q", out)
		}
		return path, out
	}
	path, _ := describe()
	if filepath.Dir(path) != filepath.Join(dir, "rex-sdk-go") || !strings.HasPrefix(filepath.Base(path), "test-") {
		t.Errorf("module path = %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var r registry
	if err := json.Unmarshal(data[bytes.IndexByte(data, '{'):bytes.LastIndexByte(data, '}')+1], &r); err != nil {
		t.Fatal(err)
	}
	want := registry{Name: "test", Actions: []registryAction{
		{Name: "bye", Title: "Bye ]] ]=]", Category: "Other"},
		{Name: "hello", Title: "Hello", Category: "test", Key: "alt+cmd+h"},
	}}
	if !reflect.DeepEqual(r, want) {
		t.Errorf("module = %s", data)
	}
	if !bytes.Contains(data, []byte("rex.json.decode([==[")) {
		t.Errorf("the long string doesn't fit the titles: %s", data)
	}

	// Unchanged: not written again, so the module keeps its time.
	old := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	os.Chtimes(path, old, old)
	if again, _ := describe(); again != path {
		t.Errorf("second path = %s, want %s", again, path)
	}
	if fi, err := os.Stat(path); err != nil || !fi.ModTime().Equal(old) {
		t.Errorf("module written again: %v", err)
	}

	// Another init.lua line for the same program gets its own module.
	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = append([]string{args[0], "--other"}, args[1:]...)
	if other, _ := describe(); other == path {
		t.Error("different arguments share a module")
	}

	empty := NewApp(nil, "empty")
	if err := empty.describe(io.Discard); err == nil {
		t.Error("an app without actions described itself")
	}
	bad := NewApp(nil, "Bad Name")
	bad.Action(Action{Name: "x", Title: "X", Handler: h})
	if err := bad.describe(io.Discard); err == nil {
		t.Error("an invalid app name described itself")
	}
}

func TestInstallModule(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(rexEnv, exe)
	path, err := Install(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "local rex_cli = [["+exe+"]]\n") {
		t.Errorf("the module doesn't record %s", exe)
	}
	if strings.Replace(string(data), "[["+exe+"]]", `""`, 1) != LuaModule() {
		t.Error("Install changed more than the rex CLI line")
	}
}

func TestLuaString(t *testing.T) {
	for s, want := range map[string]string{
		"/usr/bin/rex": "[[/usr/bin/rex]]",
		"a]]b":         "[=[a]]b]=]",
		"a]=]b]":       "[==[a]=]b]]==]",
		"x]":           "[=[x]]=]",
	} {
		if got := luaString(s); got != want {
			t.Errorf("luaString(%q) = %s, want %s", s, got, want)
		}
	}
}

func captureStdout(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = stdout }()
	f()
	w.Close()
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestHandleAction(t *testing.T) {
	app := NewApp(nil, "test")
	var got ActionRequest
	app.Action(Action{Name: "hello", Title: "Hello", Handler: func(ctx context.Context, req ActionRequest) error {
		got = req
		if string(req.Args) == `{"fail":true}` {
			return errors.New("boom")
		}
		if string(req.Args) == `{"panic":true}` {
			panic("oops")
		}
		return nil
	}})
	run := func(env string) (bool, error) {
		t.Setenv(actionEnv, env)
		return app.HandleAction(context.Background())
	}

	os.Unsetenv(actionEnv)
	if ok, err := app.HandleAction(context.Background()); ok || err != nil {
		t.Errorf("without a request: %v, %v", ok, err)
	}
	ok, err := run(`{"action":"hello","args":{"x":1},"ctx":{"session_id":"session:1","block_id":"block:1","client_id":"client:1","origin":"palette"}}`)
	want := ActionRequest{Action: "hello", SessionID: "session:1", BlockID: "block:1", ClientID: "client:1", Origin: "palette", Args: json.RawMessage(`{"x":1}`)}
	if !ok || err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("HandleAction = %v, %v; request %+v", ok, err, got)
	}
	if _, set := os.LookupEnv(actionEnv); set {
		t.Error("the request stays in the environment")
	}
	if _, err := run(`{"action":"hello","args":[],"ctx":{}}`); err != nil || got.Args != nil {
		t.Errorf("empty args: %v, %s", err, got.Args)
	}
	if _, err := run(`{"action":"hello","args":{"fail":true}}`); err == nil || err.Error() != "boom" {
		t.Errorf("failing handler: %v", err)
	}
	if _, err := run(`{"action":"hello","args":{"panic":true}}`); err == nil || !strings.Contains(err.Error(), "oops") {
		t.Errorf("panicking handler: %v", err)
	}
	if ok, err := run(`{"action":"nope"}`); !ok || err == nil {
		t.Errorf("unknown action: %v, %v", ok, err)
	}
}

func TestAppEvents(t *testing.T) {
	c := fakeClient(t)
	app := NewApp(c, "test")
	got := make(chan Event, 4)
	On(app, func(ctx context.Context, e BlockClosedEvent) error {
		got <- e
		return errors.New("handler failed")
	})
	errs := make(chan error, 4)
	app.OnError = func(err error) { errs <- err }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- app.Run(ctx) }()
	select {
	case e := <-got:
		if e.Info().BlockID != "block:9" {
			t.Errorf("event = %+v", e)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no event")
	}
	if err := <-errs; err.Error() != "handler failed" {
		t.Errorf("OnError got %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("Run = %v", err)
	}
}

func TestActionValidation(t *testing.T) {
	app := NewApp(nil, "x")
	h := func(context.Context, ActionRequest) error { return nil }
	for _, name := range []string{"", "Bad", "has.dot", "rexsdk_x"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Action(%q) didn't panic", name)
				}
			}()
			app.Action(Action{Name: name, Title: "t", Handler: h})
		}()
	}
}

func TestNewClientInAction(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(serverEnv, "unix:///tmp/x.sock")
	t.Setenv(rexEnv, exe)
	c, err := NewClient()
	if err != nil || c.server != "unix:///tmp/x.sock" || c.bin != exe {
		t.Errorf("NewClient = %+v, %v", c, err)
	}
	if c, _ := NewClient(WithServer("devbox")); c.server != "devbox" {
		t.Errorf("WithServer lost to %s: %q", serverEnv, c.server)
	}
}
