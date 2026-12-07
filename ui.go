package rex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// Prompts appear in the command palette of every connected Rex app; the first
// answer wins. They need the rexsdk Lua module (see Install). Cancelling ctx
// ends the wait. Without a Timeout or a ctx deadline, Rex waits 5 minutes.

// PickItem is one row of a Pick list.
type PickItem struct {
	ID       string `json:"id"`                 // required and unique; what Pick returns
	Title    string `json:"title,omitempty"`    // defaults to ID
	Subtitle string `json:"subtitle,omitempty"` // a second, quieter line
	Icon     string `json:"icon,omitempty"`     // document, folder, branch, terminal, code, server, database, package, globe, link, person, tag, clock, star, gear, or plus
	Detail   string `json:"detail,omitempty"`   // short text at the end of the row
	Selected bool   `json:"selected,omitempty"` // starts ticked, for PickMany
}

// PickOptions describes a searchable list. At most 2,000 items.
type PickOptions struct {
	Title       string // required
	Placeholder string // hint in the filter field
	Value       string // initial filter text
	Confirm     string // label of the row that submits
	Items       []PickItem
	// AllowOther lets the person answer with the filter text instead of an
	// item. Pick then returns a PickItem with an empty ID and the text as Title.
	AllowOther bool
	Timeout    time.Duration
}

// InputOptions describes a one-line text field.
type InputOptions struct {
	Title       string // required
	Placeholder string
	Value       string // initial text
	Confirm     string
	Timeout     time.Duration
}

// ConfirmOptions describes a yes/no question, shown as a two-item Pick.
type ConfirmOptions struct {
	Title   string // the question; required
	Message string // shown under the Yes row
	Yes, No string // row labels; default "Yes" and "No"
	Timeout time.Duration
}

type promptSpec struct {
	Title       string     `json:"title"`
	Placeholder string     `json:"placeholder,omitempty"`
	Value       string     `json:"value,omitempty"`
	Confirm     string     `json:"confirm,omitempty"`
	Timeout     int        `json:"timeout,omitempty"`
	Items       []PickItem `json:"items,omitempty"`
	Multiple    bool       `json:"multiple,omitempty"`
	AllowOther  bool       `json:"allow_other,omitempty"`
}

// Pick shows a searchable list and returns the chosen item.
func (c *Client) Pick(ctx context.Context, o PickOptions) (PickItem, error) {
	v, err := c.prompt(ctx, "pick", promptSpec{
		Title: o.Title, Placeholder: o.Placeholder, Value: o.Value, Confirm: o.Confirm,
		Items: o.Items, AllowOther: o.AllowOther, Timeout: timeoutSecs(ctx, o.Timeout),
	})
	if err != nil {
		return PickItem{}, err
	}
	var other struct{ Text *string }
	if json.Unmarshal(v, &other) == nil && other.Text != nil {
		return PickItem{Title: *other.Text}, nil
	}
	var id string
	if err := json.Unmarshal(v, &id); err != nil {
		return PickItem{}, fmt.Errorf("rex: unexpected pick result %s", v)
	}
	for _, it := range o.Items {
		if it.ID == id {
			return it, nil
		}
	}
	return PickItem{ID: id}, nil
}

// PickMany shows a list where any number of items can be ticked, and returns
// the ticked items in list order. It may return none.
func (c *Client) PickMany(ctx context.Context, o PickOptions) ([]PickItem, error) {
	v, err := c.prompt(ctx, "pick", promptSpec{
		Title: o.Title, Placeholder: o.Placeholder, Value: o.Value, Confirm: o.Confirm,
		Items: o.Items, Multiple: true, Timeout: timeoutSecs(ctx, o.Timeout),
	})
	if err != nil {
		return nil, err
	}
	var ids []string
	if string(v) != "{}" { // Lua sends an empty list as {}
		if err := json.Unmarshal(v, &ids); err != nil {
			return nil, fmt.Errorf("rex: unexpected pick result %s", v)
		}
	}
	chosen := make(map[string]bool, len(ids))
	for _, id := range ids {
		chosen[id] = true
	}
	var items []PickItem
	for _, it := range o.Items {
		if chosen[it.ID] {
			items = append(items, it)
		}
	}
	return items, nil
}

// Input asks for a line of text and returns it exactly as typed. It may be empty.
func (c *Client) Input(ctx context.Context, o InputOptions) (string, error) {
	v, err := c.prompt(ctx, "input", promptSpec{
		Title: o.Title, Placeholder: o.Placeholder, Value: o.Value, Confirm: o.Confirm,
		Timeout: timeoutSecs(ctx, o.Timeout),
	})
	if err != nil {
		return "", err
	}
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		return "", fmt.Errorf("rex: unexpected input result %s", v)
	}
	return s, nil
}

// Confirm asks a yes/no question. Closing the prompt counts as no.
func (c *Client) Confirm(ctx context.Context, o ConfirmOptions) (bool, error) {
	yes, no := o.Yes, o.No
	if yes == "" {
		yes = "Yes"
	}
	if no == "" {
		no = "No"
	}
	it, err := c.Pick(ctx, PickOptions{
		Title:   o.Title,
		Items:   []PickItem{{ID: "yes", Title: yes, Subtitle: o.Message}, {ID: "no", Title: no}},
		Timeout: o.Timeout,
	})
	if errors.Is(err, ErrCancelled) {
		return false, nil
	}
	return it.ID == "yes", err
}

func (c *Client) prompt(ctx context.Context, kind string, spec promptSpec) (json.RawMessage, error) {
	var res struct {
		Value  json.RawMessage `json:"value"`
		Reason string          `json:"reason"`
		Detail string          `json:"detail"`
	}
	err := c.Invoke(ctx, "rexsdk_prompt", map[string]any{"kind": kind, "spec": spec}, &res)
	if e := (*Error)(nil); errors.As(err, &e) && strings.Contains(e.Message, `"rexsdk_prompt"`) {
		return nil, ErrModuleNotInstalled
	}
	if err != nil {
		return nil, err
	}
	if res.Reason != "" {
		return nil, &PromptError{Reason: res.Reason, Detail: res.Detail}
	}
	return res.Value, nil
}

// timeoutSecs is the prompt's timeout in whole seconds: the shorter of d and
// the time left before ctx's deadline, at most Rex's limit of an hour. 0
// leaves Rex's default.
func timeoutSecs(ctx context.Context, d time.Duration) int {
	if dl, ok := ctx.Deadline(); ok && (d == 0 || time.Until(dl) < d) {
		d = time.Until(dl)
	}
	if d <= 0 {
		return 0
	}
	return min(max(int(math.Ceil(d.Seconds())), 1), 3600)
}
