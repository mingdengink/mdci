package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

const testTag = "0123456789abcdef0123456789abcdef01234567"

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		args, remote string
		want         []options
		watch        bool
	}{
		{"", "https://github.com/mingdengink/tutor_server.git", []options{{Project: "server"}}, false},
		{"-w", "git@github.com:mingdengink/tutor_manager.git", []options{{Project: "manager"}}, true},
		{"kserver kmanager -v", "", []options{{Project: "kserver"}, {Project: "kmanager"}}, true},
		{"", "git@github.com:mingdengink/kaoyan_manager.git", []options{{Project: "kmanager"}}, false},
		{"server manager --watch", "", []options{{Project: "server"}, {Project: "manager"}}, true},
		{"apk msix website", "", []options{{Project: "apk"}, {Project: "msix"}, {Project: "website"}}, false},
	} {
		got, watch, err := parse(strings.Fields(tc.args), func() string { return tc.remote })
		if err != nil || watch != tc.watch || !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v %v %v", tc.args, got, watch, err)
		}
	}
	for _, args := range []string{"all", "all -w", "main", "manager-main", "server-v1.2.2", "v1.2.2", "manager apk", "manager msix", "server server", "server v1.2.2", "server main", "server/v1.2.2", "server-v1.2", "server-", "--typo", "unknown", "all-v1.2.3", "all server", "manager-v1.0.0 apk", "server server-v1.2.3", "v1.2.3 manager"} {
		if _, _, err := parse(strings.Fields(args), func() string { return "git@github.com:mingdengink/tutor_server.git" }); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
	for _, url := range []string{"", "https://github.com/other/server.git", "https://github.com/mingdengink/mdci.git", "https://github.com.evil/mingdengink/server.git"} {
		if _, _, err := parse(nil, func() string { return url }); err == nil {
			t.Errorf("accepted %s", url)
		}
	}
}

func TestBatch(t *testing.T) {
	var watched atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/workflows/build.yml/dispatches":
			var b struct{ Inputs options }
			if json.NewDecoder(r.Body).Decode(&b) != nil {
				t.Error("invalid dispatch")
			}
			if b.Inputs.Version != map[string]string{"server": "v2026.1215.1", "website": "v2026.1215.2", "manager": "v2026.1215.3"}[b.Inputs.Project] {
				t.Error("wrong release version", b.Inputs)
			}
			switch b.Inputs.Project {
			case "server":
				fmt.Fprint(w, `{"workflow_run_id":10}`)
			case "manager":
				fmt.Fprint(w, `{"workflow_run_id":20}`)
			default:
				w.WriteHeader(403)
			}
		case "/runs/10":
			watched.Add(1)
			fmt.Fprint(w, `{"status":"completed","conclusion":"success"}`)
		case "/runs/20":
			watched.Add(1)
			fmt.Fprint(w, `{"status":"completed","conclusion":"failure"}`)
		default:
			t.Error("unexpected route")
			w.WriteHeader(400)
		}
	}))
	defer s.Close()
	a := api{s.URL, "test", s.Client()}
	err := a.batch(context.Background(), []options{{Project: "server", TagID: testTag, Version: "v2026.1215.1"}, {Project: "website", TagID: testTag, Version: "v2026.1215.2"}, {Project: "manager", TagID: testTag, Version: "v2026.1215.3"}}, true, 0)
	if watched.Load() != 2 || err == nil || !strings.Contains(err.Error(), "manager") || !strings.Contains(err.Error(), "website") {
		t.Fatal(err, watched.Load())
	}
}

func TestDispatchAndWatch(t *testing.T) {
	for _, end := range []string{"success", "cancelled", "failure"} {
		t.Run(end, func(t *testing.T) {
			polls := 0
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer test" || r.Header.Get("X-GitHub-Api-Version") != "2026-03-10" {
					t.Error("missing headers")
				}
				switch r.Method + " " + r.URL.Path {
				case "POST /workflows/build.yml/dispatches":
					var body struct {
						Ref    string
						Inputs map[string]string
					}
					if json.NewDecoder(r.Body).Decode(&body) != nil || body.Ref != "main" || len(body.Inputs) != 3 || body.Inputs["version"] != "v2026.1215.1" || body.Inputs["project"] != "server" || body.Inputs["tag_id"] != testTag {
						t.Errorf("bad inputs: %+v", body)
					}
					fmt.Fprint(w, `{"workflow_run_id":49230164636,"html_url":"https://example.org/run"}`)
				case "GET /runs/49230164636":
					polls++
					if polls == 1 {
						fmt.Fprint(w, `{"status":"in_progress"}`)
						return
					}
					fmt.Fprintf(w, `{"status":"completed","conclusion":%q}`, end)
				case "GET /runs/49230164636/jobs":
					fmt.Fprint(w, `{"jobs":[{"name":"build (server)","status":"in_progress"}]}`)
				default:
					t.Errorf("unexpected route %s", r.URL)
					w.WriteHeader(400)
				}
			}))
			defer s.Close()
			a := api{s.URL, "test", s.Client()}
			run, err := a.dispatch(context.Background(), options{Project: "server", TagID: testTag, Version: "v2026.1215.1"})
			if err != nil || run.ID != 49230164636 {
				t.Fatal(run, err)
			}
			err = a.watch(context.Background(), run.ID, 0, "server")
			if (err == nil) != (end == "success") {
				t.Fatal(end, err)
			}
		})
	}
}

func TestNoFalseSuccess(t *testing.T) {
	for _, code := range []int{200, 204, 403, 422} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			if code != 204 {
				fmt.Fprint(w, "{}")
			}
		}))
		a := api{s.URL, "test", s.Client()}
		_, err := a.dispatch(context.Background(), options{Project: "manager", TagID: testTag, Version: "v2026.1215.3"})
		s.Close()
		if err == nil {
			t.Errorf("unexpected success %d", code)
		}
	}
}

func TestKaoyanDeploy(t *testing.T) {
	for _, p := range []string{"kserver", "kmanager"} {
		if (options{Project: p}).repo() != "kaoyan_"+p[1:] {
			t.Fatal(p)
		}
		for _, state := range []string{"success", "skipped"} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/jobs") {
					fmt.Fprintf(w, `{"jobs":[{"name":"deploy","conclusion":%q}]}`, state)
					return
				}
				fmt.Fprint(w, `{"status":"completed","conclusion":"success"}`)
			}))
			a := api{base: srv.URL, client: srv.Client()}
			err := a.watch(context.Background(), 1, 0, p)
			srv.Close()
			if (err == nil) != (state == "success") {
				t.Fatal(p, state, err)
			}
		}
	}
}
