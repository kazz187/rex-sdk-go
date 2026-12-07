// Package rex is a Go SDK for Superlogical Rex.
//
// It drives Rex through the rex CLI, which is Rex's documented interface: the
// server API (rex api call), events (rex events) and Lua (rex do). Native UI
// and custom actions need the rexsdk Lua module in init.lua; see Install.
package rex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"
)

// Client runs rex commands against one Rex server. It holds no connection,
// so it is cheap, safe for concurrent use, and needs no Close.
type Client struct {
	bin    string
	server string
}

// Option configures a Client.
type Option func(*Client)

// WithServer selects the server, as a host label from `rex hosts` or a server
// address. It is passed to rex as -S. The default is the server that ran this
// program for an action (REXSDK_SERVER), else the local server.
func WithServer(server string) Option { return func(c *Client) { c.server = server } }

// WithBinary sets the path of the rex CLI. The default is the rex recorded by
// Install (rexsdk install) when Rex runs this program for an action
// (REXSDK_REX), else rex from PATH, or from REX_BIN_DIR, which Rex sets in its
// terminals.
func WithBinary(path string) Option { return func(c *Client) { c.bin = path } }

// NewClient returns a Client. It fails only when the rex CLI can't be found.
func NewClient(opts ...Option) (*Client, error) {
	c := &Client{server: os.Getenv(serverEnv)}
	for _, o := range opts {
		o(c)
	}
	if c.bin != "" {
		return c, nil
	}
	if p := os.Getenv(rexEnv); p != "" {
		if _, err := os.Stat(p); err == nil {
			c.bin = p
			return c, nil
		}
	}
	if p, err := exec.LookPath("rex"); err == nil {
		c.bin = p
		return c, nil
	}
	if dir := os.Getenv("REX_BIN_DIR"); dir != "" {
		p := filepath.Join(dir, "rex")
		if _, err := os.Stat(p); err == nil {
			c.bin = p
			return c, nil
		}
	}
	return nil, fmt.Errorf("rex: the rex CLI was not found in PATH or REX_BIN_DIR")
}

// Call calls a server API method, such as session.list, with in encoded as
// its JSON arguments, and decodes the result into out. in and out may be nil.
// `rex api list` and `rex api describe METHOD` document every method.
func (c *Client) Call(ctx context.Context, method string, in, out any) error {
	body := []byte("{}")
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return fmt.Errorf("rex: encoding %s arguments: %w", method, err)
		}
	}
	stdout, err := c.run(ctx, body, "api", "call", method, "-")
	if err != nil {
		return err
	}
	return decode(method, stdout, out)
}

// Eval runs a Lua script with `rex do`. The script reads args as rex.args and
// whatever it returns is decoded into out. Scripts run in the rex CLI, on this
// machine, so they can't use rex.ui; see Pick and Input for that. A script
// must not print, because its output is read as the result.
func (c *Client) Eval(ctx context.Context, script string, args, out any) error {
	return c.do(ctx, []string{"-e", script}, args, out)
}

// Invoke runs a server action, such as one init.lua defines with rex.action,
// and decodes its result into out.
func (c *Client) Invoke(ctx context.Context, action string, args, out any) error {
	return c.do(ctx, []string{action}, args, out)
}

func (c *Client) do(ctx context.Context, target []string, args, out any) error {
	argv := append([]string{"do"}, target...)
	var stdin []byte
	if args != nil {
		var err error
		if stdin, err = json.Marshal(args); err != nil {
			return fmt.Errorf("rex: encoding arguments: %w", err)
		}
		argv = append(argv, "--args", "-")
	}
	stdout, err := c.run(ctx, stdin, append(argv, "--json")...)
	if err != nil {
		return err
	}
	return decode(target[0], stdout, out)
}

func decode(what string, data []byte, out any) error {
	data = bytes.TrimSpace(data)
	if out == nil || len(data) == 0 || string(data) == "null" {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("rex: decoding %s result: %w", what, err)
	}
	return nil
}

// command builds a rex command. Cancelling ctx interrupts rex, as Ctrl-C
// would, so it can end what it started on the server, and kills it if it
// hasn't exited a few seconds later.
func (c *Client) command(ctx context.Context, args ...string) *exec.Cmd {
	var argv []string
	if c.server != "" {
		argv = append(argv, "-S", c.server)
	}
	if d, ok := ctx.Deadline(); ok {
		secs := math.Ceil(time.Until(d).Seconds())
		argv = append(argv, "--timeout", strconv.Itoa(max(int(secs), 1))+"s")
	}
	cmd := exec.CommandContext(ctx, c.bin, append(argv, args...)...)
	cmd.Cancel = func() error {
		if runtime.GOOS == "windows" {
			return cmd.Process.Kill()
		}
		return cmd.Process.Signal(os.Interrupt)
	}
	cmd.WaitDelay = 3 * time.Second
	return cmd
}

func (c *Client) run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	cmd := c.command(ctx, args...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("rex %s: %w", args[0], ctx.Err())
		}
		return nil, newError(err, stderr.String())
	}
	return stdout.Bytes(), nil
}
