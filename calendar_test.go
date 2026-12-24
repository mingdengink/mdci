package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalCalendar(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 1, 0, 0, time.FixedZone("device", 9*3600))
	for _, tc := range []struct {
		at   time.Time
		tags []string
		want string
	}{
		{now, []string{"v1.4.29", "v2026.1231.99", "v2027.101.1-beta", "v2027.229.1"}, "v2027.101.1"},
		{now.UTC(), nil, "v2026.1231.1"},
		{now, []string{"v2027.101.11", "v2027.101.9"}, "v2027.101.12"},
		{now, []string{"v2027.101.99"}, ""},
		{now, []string{"v2027.102.1"}, ""},
		{time.Date(2028, 2, 29, 1, 0, 0, 0, time.UTC), nil, "v2028.229.1"},
	} {
		got, err := nextVersion(tc.at, tc.tags)
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("%v %v: %q %v", tc.at, tc.tags, got, err)
		}
	}
}

func TestPrepareAndDispatch(t *testing.T) {
	for _, conflict := range []bool{true, false} {
		var events []string
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			events = append(events, r.Method+" "+r.URL.Path)
			switch r.URL.Path {
			case "/tutor_server/tags":
				if r.URL.Query().Get("page") == "1" {
					json.NewEncoder(w).Encode(make([]struct{}, 100))
				} else {
					fmt.Fprint(w, `[{"name":"v2026.1214.9"}]`)
				}
			case "/tutor_server/git/ref/heads/main":
				fmt.Fprint(w, `{"object":{"sha":"abc"}}`)
			case "/tutor_server/git/tags":
				var v struct{ Tag, Object, Type string }
				if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&v) != nil || v.Tag != "v2026.1214.10" || v.Object != "abc" || v.Type != "commit" {
					t.Error("bad tag object")
				}
				fmt.Fprintf(w, `{"sha":"%s"}`, testTag)
			case "/tutor_server/git/refs":
				var b struct{ Ref, SHA string }
				if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&b) != nil || b.Ref != "refs/tags/v2026.1214.10" || b.SHA != testTag {
					t.Error("bad tag")
				}
				if conflict {
					w.WriteHeader(422)
					return
				}
				fmt.Fprintf(w, `{"ref":"refs/tags/v2026.1214.10","object":{"sha":"%s"}}`, testTag)
			case "/workflows/build.yml/dispatches":
				var b struct{ Inputs options }
				if json.NewDecoder(r.Body).Decode(&b) != nil || b.Inputs.TagID != testTag || b.Inputs.Version != "v2026.1214.10" {
					t.Error("bad dispatch")
				}
				fmt.Fprint(w, `{"workflow_run_id":1}`)
			default:
				t.Error(r.URL.Path)
				w.WriteHeader(400)
			}
		}))
		a := api{s.URL, "token", s.Client()}
		b := []options{{Project: "server"}}
		ctx := context.Background()
		err := a.prepare(ctx, b, time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC))
		if err == nil {
			err = a.batch(ctx, b[:1], false, 0)
		}
		s.Close()
		if conflict != (err != nil) || len(events) != map[bool]int{true: 5, false: 6}[conflict] {
			t.Fatal(events, err)
		}
	}
}

func TestManagerVersionLocal(t *testing.T) {
	for _, cmd := range []string{"git", "dart"} {
		if _, err := exec.LookPath(cmd); err != nil {
			t.Skip(err)
		}
	}
	root := filepath.Join(t.TempDir(), "发布 test")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "test")
	t.Setenv("GIT_COMMITTER_NAME", "test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.invalid")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.invalid")
	// Isolate all writes in a local bare repository.
	remote := filepath.Join(root, "remote.git")
	local := filepath.Join(root, "manager")
	ctx := context.Background()
	run := func(dir string, args ...string) string {
		t.Helper()
		out, err := git(ctx, dir, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	run(root, "init", "--bare", "-b", "main", remote)
	run(root, "init", "-b", "main", local)
	run(local, "remote", "add", "origin", remote)
	run(local, "config", "core.autocrlf", "false")
	for file, body := range map[string]string{
		"pubspec.yaml":        "name: manager\r\nversion: 1.4.29\r\n",
		"lib/main.dart":       "void main( ){}\n",
		"test/main_test.dart": "void main( ){}\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(local, file)), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(local, file), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	run(local, "add", ".")
	run(local, "commit", "-m", "fixture")
	run(local, "push", "origin", "main")
	p := plan{"manager", "v2026.1214.1", run(local, "rev-parse", "HEAD")}
	// Real Dart must format both directories, then stop before committing extra changes.
	if _, err := updateManager(ctx, local, p); err == nil {
		t.Fatal("accepted unrelated formatting changes")
	}
	for _, file := range []string{"lib/main.dart", "test/main_test.dart"} {
		data, err := os.ReadFile(filepath.Join(local, file))
		if err != nil || strings.TrimSpace(string(data)) != "void main() {}" {
			t.Fatalf("%s: %q, %v", file, data, err)
		}
	}
	if run(remote, "rev-parse", "main") != p.sha {
		t.Fatal("pushed before format checks passed")
	}
	run(local, "restore", "pubspec.yaml")
	run(local, "add", "lib", "test")
	run(local, "commit", "-m", "formatted fixture")
	run(local, "push", "origin", "main")
	p.sha = run(local, "rev-parse", "HEAD")
	if err := publishManager(ctx, local, p); err != nil {
		t.Fatal(err)
	}
	sha := run(remote, "rev-parse", "refs/tags/"+p.tag+"^{tag}^{commit}")
	if sha == p.sha || run(remote, "rev-parse", "main") != sha || run(remote, "show", "main:pubspec.yaml") != "name: manager\r\nversion: 2026.1214.1" {
		t.Fatal("incorrect branch or manifest")
	}
	if _, err := updateManager(ctx, local, p); err == nil {
		t.Fatal("accepted stale HEAD")
	}
	p.sha = sha
	if err := publishManager(ctx, local, p); err == nil {
		t.Fatal("published a duplicate tag")
	}
}
