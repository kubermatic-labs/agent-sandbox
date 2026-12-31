package remote

import (
	"slices"
	"strings"
	"testing"
)

func TestTmuxVersion(t *testing.T) {
	for out, want := range map[string]string{
		"tmux 3.6\n": "3.6", "tmux 3.5a\n": "3.5a", "tmux 3.3a\n": "3.3a", "tmux 4.0\n": "4.0", "tmux next-3.7\n": "next-3.7",
		"tmux 3.2a\n": "", "tmux 2.9\n": "", "tmux master\n": "", "": "", "tmux 3.6\nmore\n": "",
	} {
		if got := parseTmuxVersion(out); got != want {
			t.Errorf("%q: got %q, want %q", out, got, want)
		}
	}
}

func TestTmuxCommandLines(t *testing.T) {
	s := &store{data: "/d", runtime: "/r"}
	for _, tt := range []struct {
		got  []string
		want string // separated by spaces
	}{
		{s.startArgs("abcd1234", "/bin/agent-sandbox", 100, 30), "-u -S /r/abcd1234.sock -f /r/abcd1234.conf new-session -d -s asb -x 100 -y 30 -- /bin/agent-sandbox _remote-session abcd1234"},
		{s.attachArgs("abcd1234"), "-N -u -S /r/abcd1234.sock -f /dev/null attach-session -t =asb"},
		{scopeArgs("abcd1234", "tmux", "-u"), "--user --scope --quiet --collect --unit=agent-sandbox-remote-abcd1234 -- tmux -u"},
	} {
		if !slices.Equal(tt.got, strings.Fields(tt.want)) {
			t.Errorf("got  %q\nwant %s", tt.got, tt.want)
		}
	}
}

func TestTmuxEnv(t *testing.T) {
	t.Setenv("TMUX", "/tmp/other,1,0")
	t.Setenv("TMUX_PANE", "%0")
	t.Setenv("TERM", "dumb")
	env := tmuxEnv()
	if !slices.Contains(env, "TERM=xterm-256color") || slices.Contains(env, "TERM=dumb") {
		t.Error("tmux gets a terminal type it cannot use")
	}
	for _, kv := range env {
		if strings.HasPrefix(kv, "TMUX") {
			t.Errorf("%s is passed on", kv)
		}
	}
}
