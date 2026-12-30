package overview

import (
	"reflect"
	"testing"

	"k8c.io/agent-sandbox/desktop/internal/cli"
)

func TestMake(t *testing.T) {
	s := cli.Status{
		Sandboxes: []cli.Sandbox{
			{Name: "default", ProjectID: "shop-1", ProjectRoot: "/src/shop"},
			{Name: "dev", ProjectID: "shop-1", ProjectRoot: "/src/shop"},
			{Name: "default", ProjectID: "gone-1", ProjectRoot: "/src/gone"},
			{Name: "default", ProjectID: "old-1"}, // root unknown
		},
		Findings: []cli.Finding{
			{ProjectID: "shop-1", Path: "/elsewhere/.envrc"},
			{ProjectID: "blog-1", Path: "/src/blog/sub/.envrc"},
			{ProjectID: "x-1", Path: "/src/blogs/.envrc"},
		},
	}
	o := Make(s, []string{"/src/shop", "/src/blog", "/src"}, func(r string) bool { return r == "/src/gone" })
	if want := []Project{
		{Root: "/src/blog", Opened: true},
		{Root: "/src/gone", Missing: true},
		{Root: "/src/shop", Opened: true},
		{Root: "/src", Opened: true},
	}; !reflect.DeepEqual(o.Projects, want) {
		t.Errorf("%+v", o.Projects)
	}
	for i, want := range []string{"/src/shop", "/src/blog", "/src"} {
		if got := o.Findings[i].ProjectRoot; got != want {
			t.Errorf("finding %d: %q, want %q", i, got, want)
		}
	}
	if len(o.Sandboxes) != 4 {
		t.Errorf("%+v", o.Sandboxes)
	}
}

// The window relies on lists, never null.
func TestMakeEmpty(t *testing.T) {
	if o := Make(cli.Status{}, nil, Missing); o.Projects == nil || o.Sandboxes == nil || o.Findings == nil {
		t.Errorf("%+v", o)
	}
}
