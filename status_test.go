package rex

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func TestProgramStatusSequence(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	tests := []struct {
		s    ProgramStatus
		want string
	}{
		{ProgramStatus{State: StateIdle}, "state=idle"},
		{ProgramStatus{ID: "migration", State: StateWorking, App: "schema-reviewer", Title: "Database Migration", Progress: 40, Message: "Applying schema changes"},
			"state=working:id=migration:progress=40:app=schema-reviewer:title=" + b64("Database Migration") + ":msg=" + b64("Applying schema changes")},
		{ProgramStatus{ID: "impl/review", State: StateBlocked, Kind: KindPermission}, "state=blocked:id=impl/review:kind=permission"},
		{ProgramStatus{State: StateDone, Kind: KindAuth, Progress: 50}, "state=done"}, // kind and progress only apply to some states
		{ProgramStatus{State: StateError, Message: "a\x1b]0;evil\x07\nb"}, "state=error:msg=" + b64("a ]0;evil  b")},
	}
	for _, tt := range tests {
		got, err := tt.s.Sequence()
		if err != nil {
			t.Errorf("%+v: %v", tt.s, err)
			continue
		}
		if want := "\x1b]7501;" + tt.want + "\x1b\\"; got != want {
			t.Errorf("%+v:\n got %q\nwant %q", tt.s, got, want)
		}
	}

	for _, bad := range []ProgramStatus{
		{State: "clear"},
		{State: "unknown"},
		{State: StateIdle, ID: "a:b"},
		{State: StateIdle, ID: "a//b"},
		{State: StateIdle, ID: strings.Repeat("x", 33)},
		{State: StateIdle, App: "has space"},
	} {
		if _, err := bad.Sequence(); err == nil {
			t.Errorf("%+v: no error", bad)
		}
	}
}

func TestEncodeTextLimit(t *testing.T) {
	long := strings.Repeat("あ", 1000) // 3000 bytes
	dec, _ := base64.StdEncoding.DecodeString(encodeText(long, 2048))
	if len(dec) > 2048 || !strings.HasPrefix(long, string(dec)) {
		t.Errorf("decoded %d bytes", len(dec))
	}
}

func TestStatusReporter(t *testing.T) {
	var buf bytes.Buffer
	r := NewStatusReporter(&buf)
	if err := r.Report(ProgramStatus{ID: "a", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	if err := r.Clear("a"); err != nil {
		t.Fatal(err)
	}
	if want := "\x1b]7501;state=done:id=a\x1b\\\x1b]7501;state=clear:id=a\x1b\\"; buf.String() != want {
		t.Errorf("wrote %q", buf.String())
	}
}
