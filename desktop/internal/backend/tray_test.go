package backend

import (
	"context"
	"strings"
	"testing"
)

func TestTrayListsRunningSandboxes(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	a, env, home, _ := world(t, version1+`
echo '{"version":1,"findings":[],"sandboxes":[
 {"name":"default","projectId":"a","projectRoot":"`+root+`","state":"running"},
 {"name":"old","projectId":"a","projectRoot":"`+root+`","state":"exited"},
 {"name":"default","projectId":"b","projectRoot":"/gone/project","state":"running"}]}'`)
	if _, err := a.connect(ctx, env, home); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Status(ctx, localHost); err != nil {
		t.Fatal(err)
	}
	ui := a.ui.(*fakeUI)
	// No command works in a folder that is gone.
	if want := "true [{local  " + root + " default}]"; ui.tray != want {
		t.Errorf("%s, want %s", ui.tray, want)
	}
	s := a.store.Settings()
	s.Tray = false
	if err := a.SaveSettings(s); err != nil || !strings.HasPrefix(ui.tray, "false") {
		t.Errorf("%v, %s", err, ui.tray)
	}
}

func TestTrayLabel(t *testing.T) {
	s := TraySandbox{Root: "/src/my_\u202eshop\n", Name: "dev"}
	if got := s.Label(); got != "my_\ufffdshop\ufffd · dev" {
		t.Errorf("%q", got)
	}
	s.HostName = "box"
	if got := s.Label(); got != "box: my_\ufffdshop\ufffd · dev" {
		t.Errorf("%q", got)
	}
}
