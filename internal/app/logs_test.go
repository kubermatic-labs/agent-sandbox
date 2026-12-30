package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"k8c.io/agent-sandbox/internal/podman"
	"k8c.io/agent-sandbox/internal/podman/podmantest"
	"k8c.io/agent-sandbox/internal/project"

	"github.com/google/go-cmp/cmp"
)

func TestLogs(t *testing.T) {
	f := &podmantest.Fake{Handler: func(args []string) podmantest.Result {
		if args[0] == "ps" {
			return podmantest.Result{Out: `[{"Id":"c1","State":"exited"}]`}
		}
		return podmantest.Result{Out: "denied \x1b[2Jevil\u009b0m.example\tö\n"}
	}}
	e := &env{proj: project.Project{ID: "p-1"}, pm: podman.Client{R: f}}
	var out bytes.Buffer
	if err := e.logs(context.Background(), LogsOptions{Name: "dev", Tail: 5}, &out); err != nil {
		t.Fatal(err)
	}
	if want := "denied [2Jevil0m.example\tö\n"; out.String() != want {
		t.Errorf("logs = %q, want %q", out.String(), want)
	}
	if err := e.logs(context.Background(), LogsOptions{Name: "dev"}, &out); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([][]string{{"logs", "--tail", "5", "c1"}, {"logs", "c1"}}, f.CallsWith("logs")); diff != "" {
		t.Errorf("(-want +got):\n%s", diff)
	}

	f.Handler = func([]string) podmantest.Result { return podmantest.Result{Out: "[]"} }
	if err := e.logs(context.Background(), LogsOptions{Name: "dev"}, &out); err == nil || !strings.Contains(err.Error(), "no sandbox dev") {
		t.Errorf("missing sandbox: %v", err)
	}
}

func TestPrintableAcrossWrites(t *testing.T) {
	var out bytes.Buffer
	p := &printable{w: &out}
	for _, b := range []byte("a\u009bb ö ©\x7f\r\n") {
		if n, err := p.Write([]byte{b}); n != 1 || err != nil {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	if want := "ab ö ©\n"; out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}
}
