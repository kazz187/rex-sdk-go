package rex

import (
	"context"
	"encoding/json"
	"strings"
)

// In Rex, a session holds windows (tabs), a window holds tiled panes and
// floating layers, and each pane is a block, such as a terminal. IDs look like
// "session:<uuid>", "window:<uuid>", and "block:<uuid>".

// Session is an entry of ListSessions.
type Session struct {
	ID    string `json:"session_id"`
	Label string `json:"label"`
}

// ListSessions lists the server's sessions.
func (c *Client) ListSessions(ctx context.Context) ([]Session, error) {
	var res struct{ Sessions []Session }
	err := c.Call(ctx, "session.list", nil, &res)
	return res.Sessions, err
}

// Layout is a tree of blocks for a new window, split, or floating layer.
// Build one with Terminal, HSplit, and VSplit.
type Layout struct {
	Block *BlockSpec `json:"block,omitempty"`
	Split *SplitSpec `json:"split,omitempty"`
}

// BlockSpec is one block. Flavor names what to create, such as
// com.superlogical.terminal.shell; `rex block types` lists the flavors.
type BlockSpec struct {
	Flavor  string `json:"flavor"`
	Label   string `json:"label,omitempty"`
	Options any    `json:"options,omitempty"`
}

// SplitSpec divides its space between two layouts. Ratio is Before's share,
// between 0 and 1; 0 means half.
type SplitSpec struct {
	Direction Direction `json:"direction"`
	Ratio     float64   `json:"ratio,omitempty"`
	Before    Layout    `json:"before"`
	After     Layout    `json:"after"`
}

// Direction is how a split divides space.
type Direction string

const (
	Horizontal Direction = "horizontal" // side by side
	Vertical   Direction = "vertical"   // one above the other
)

// TerminalOptions describes a terminal block.
type TerminalOptions struct {
	Command  []string // program and arguments; empty starts an interactive shell
	Dir      string   // working directory on the server's machine
	Label    string
	NoShell  bool // run Command directly instead of through the login shell
	KeepOpen bool // keep the terminal open after Command exits
}

// Terminal returns a layout of one terminal.
func Terminal(o TerminalOptions) Layout {
	opts := map[string]any{}
	if len(o.Command) > 0 {
		opts["command"] = o.Command
	}
	if o.Dir != "" {
		opts["cwd"] = o.Dir
	}
	if o.NoShell {
		// Without login false, macOS starts Command through login(1), which
		// hides its exit status. rex run --shell=none sends the same.
		opts["shell"], opts["login"] = "none", false
	}
	if o.KeepOpen {
		opts["exit"] = map[string]bool{"on_completion": false}
	}
	return Layout{Block: &BlockSpec{Flavor: "com.superlogical.terminal.shell", Label: o.Label, Options: opts}}
}

// HSplit puts left and right side by side. ratio is left's share; 0 means half.
func HSplit(ratio float64, left, right Layout) Layout {
	return Layout{Split: &SplitSpec{Direction: Horizontal, Ratio: ratio, Before: left, After: right}}
}

// VSplit puts top above bottom. ratio is top's share; 0 means half.
func VSplit(ratio float64, top, bottom Layout) Layout {
	return Layout{Split: &SplitSpec{Direction: Vertical, Ratio: ratio, Before: top, After: bottom}}
}

// Placed reports where new blocks went. BlockIDs are in layout order.
type Placed struct {
	SessionID string   `json:"session_id,omitempty"`
	WindowID  string   `json:"window_id,omitempty"`
	LayerID   string   `json:"layer_id,omitempty"`
	BlockIDs  []string `json:"block_ids"`
}

// SessionOptions describes a new session with one window.
type SessionOptions struct {
	Label       string // empty lets the server choose one
	WindowLabel string
	Layout      Layout // zero value means a shell
}

// CreateSession creates a session. It doesn't show it in any app.
func (c *Client) CreateSession(ctx context.Context, o SessionOptions) (*Placed, error) {
	if o.Layout == (Layout{}) {
		o.Layout = Terminal(TerminalOptions{})
	}
	win := map[string]any{"layout": o.Layout}
	if o.WindowLabel != "" {
		win["window_label"] = o.WindowLabel
	}
	req := map[string]any{"initial_windows": []any{win}}
	if o.Label != "" {
		req["label"] = o.Label
	}
	var res struct {
		SessionID      string   `json:"session_id"`
		InitialWindows []Placed `json:"initial_windows"`
	}
	if err := c.Call(ctx, "session.create", req, &res); err != nil {
		return nil, err
	}
	p := &Placed{SessionID: res.SessionID}
	if len(res.InitialWindows) > 0 {
		p.WindowID, p.BlockIDs = res.InitialWindows[0].WindowID, res.InitialWindows[0].BlockIDs
	}
	return p, nil
}

// DestroySession closes a session and every block in it.
func (c *Client) DestroySession(ctx context.Context, sessionID string) error {
	return c.Call(ctx, "session.destroy", map[string]any{"session_id": sessionID}, nil)
}

// WindowOptions describes a new window (tab).
type WindowOptions struct {
	SessionID  string // required
	Label      string
	Layout     Layout // zero value means a shell
	Background bool   // don't make it the active window
}

// NewWindow opens a window in a session.
func (c *Client) NewWindow(ctx context.Context, o WindowOptions) (*Placed, error) {
	if o.Layout == (Layout{}) {
		o.Layout = Terminal(TerminalOptions{})
	}
	req := map[string]any{"session_id": o.SessionID, "layout": o.Layout, "focus": !o.Background}
	if o.Label != "" {
		req["window_label"] = o.Label
	}
	var p Placed
	err := c.Call(ctx, "session.new_window", req, &p)
	return &p, err
}

// SplitOptions describes a new pane beside an existing one.
type SplitOptions struct {
	SessionID string // required
	AnchorID  string // block to split; empty splits the active window's focused block
	Direction Direction
	Before    bool    // put the new pane left of or above the anchor, instead of right or below
	Ratio     float64 // share of the left or top part, between 0 and 1; 0 means half
	Focus     bool
	Layout    Layout // zero value means a shell
}

// Split opens a pane beside an existing one.
func (c *Client) Split(ctx context.Context, o SplitOptions) (*Placed, error) {
	if o.Layout == (Layout{}) {
		o.Layout = Terminal(TerminalOptions{})
	}
	if o.Direction == "" {
		o.Direction = Horizontal
	}
	side := "after"
	if o.Before {
		side = "before"
	}
	req := map[string]any{"session_id": o.SessionID, "direction": o.Direction, "side": side, "focus": o.Focus, "layout": o.Layout}
	if o.AnchorID != "" {
		req["anchor_id"] = o.AnchorID
	}
	if o.Ratio != 0 {
		req["ratio"] = o.Ratio
	}
	var p Placed
	err := c.Call(ctx, "session.new_split", req, &p)
	return &p, err
}

// FloatingOptions describes a floating layer over a window.
type FloatingOptions struct {
	SessionID string     // required
	WindowID  string     // empty means the active window
	Bounds    [4]float64 // x, y, width, height as fractions of the window; zero means centered at 80%
	Focus     bool
	Layout    Layout // zero value means a shell
}

// OpenFloating opens a floating layer.
func (c *Client) OpenFloating(ctx context.Context, o FloatingOptions) (*Placed, error) {
	if o.Layout == (Layout{}) {
		o.Layout = Terminal(TerminalOptions{})
	}
	if o.Bounds == ([4]float64{}) {
		o.Bounds = [4]float64{0.1, 0.1, 0.8, 0.8}
	}
	req := map[string]any{"session_id": o.SessionID, "bounds": o.Bounds, "focus": o.Focus, "layout": o.Layout}
	if o.WindowID != "" {
		req["window_id"] = o.WindowID
	}
	var p Placed
	err := c.Call(ctx, "session.new_layer", req, &p)
	return &p, err
}

// Block is an entry of ListBlocks.
type Block struct {
	ID          string `json:"block_id"`
	Label       string `json:"label"`
	CreatorName string `json:"creator_name"` // such as com.superlogical.terminal
	Flavor      string `json:"flavor"`
	HostID      string `json:"host_id"`
	Placement   string `json:"placement"` // placed or detached
	WindowID    string `json:"window_id"`
}

// ListBlocks lists every block in a session.
func (c *Client) ListBlocks(ctx context.Context, sessionID string) ([]Block, error) {
	var res struct{ Blocks []Block }
	err := c.Call(ctx, "session.list_blocks", map[string]any{"session_id": sessionID}, &res)
	return res.Blocks, err
}

// SessionView is a session's windows and layout, from session.view.
type SessionView struct {
	SessionID      string       `json:"session_id"`
	Label          string       `json:"label"`
	Revision       int64        `json:"revision"`
	ActiveWindowID string       `json:"active_window_id"`
	Windows        []WindowView `json:"windows"`
}

type WindowView struct {
	WindowID       string      `json:"window_id"`
	Label          string      `json:"label"`
	FocusedBlockID string      `json:"focused_block_id"`
	Layers         []LayerView `json:"layers"`
}

type LayerView struct {
	LayerID string          `json:"layer_id"`
	Kind    string          `json:"kind"` // tiled or floating
	Bounds  []float64       `json:"bounds"`
	Blocks  []Block         `json:"blocks"`
	Layout  json.RawMessage `json:"layout"`
}

// View returns a session's layout.
func (c *Client) View(ctx context.Context, sessionID string) (*SessionView, error) {
	var v SessionView
	err := c.Call(ctx, "session.view", map[string]any{"session_id": sessionID}, &v)
	return &v, err
}

// CloseBlock closes a block and ends its program.
func (c *Client) CloseBlock(ctx context.Context, sessionID, blockID string) error {
	return c.Call(ctx, "block.close", map[string]any{"session_id": sessionID, "block_id": blockID}, nil)
}

// FocusBlock focuses a block.
func (c *Client) FocusBlock(ctx context.Context, sessionID, blockID string) error {
	return c.Call(ctx, "session.focus_block", map[string]any{"session_id": sessionID, "block_id": blockID}, nil)
}

// ZoomBlock makes a block fill its window, or restores the layout.
func (c *Client) ZoomBlock(ctx context.Context, sessionID, blockID string, zoom bool) error {
	return c.Call(ctx, "session.zoom_block", map[string]any{"session_id": sessionID, "block_id": blockID, "zoom": zoom}, nil)
}

// SwapBlocks exchanges the positions of two blocks.
func (c *Client) SwapBlocks(ctx context.Context, sessionID, blockID, otherID string) error {
	return c.Call(ctx, "session.swap_blocks", map[string]any{"session_id": sessionID, "block_id": blockID, "other_block_id": otherID}, nil)
}

// SendText types text into a terminal, as if from the keyboard. Use "\r" for Return.
func (c *Client) SendText(ctx context.Context, sessionID, blockID, text string) error {
	return c.Call(ctx, "com.superlogical.terminal.write", map[string]any{
		"session_id": sessionID, "block_id": blockID, "args": map[string]any{"data": text},
	}, nil)
}

// Capture returns a terminal's screen and scrollback as text.
func (c *Client) Capture(ctx context.Context, sessionID, blockID string) (string, error) {
	out, err := c.run(ctx, nil, "capture", "-s", sessionID, "-b", blockID, "--trim")
	return strings.TrimSuffix(string(out), "\n"), err
}
