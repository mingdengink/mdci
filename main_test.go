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

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		args, remote string
		want         []options
		watch        bool
	}{
		{"", "https://github.com/mingdengink/server.git", []options{{"server", ""}}, false},
		{"-w", "git@github.com:mingdengink/manager.git", []options{{"manager", ""}}, true},
		{"-w v1.2.2", "git@github.com:mingdengink/client.git", []options{{"client", "v1.2.2"}}, true},
		{"main --watch", "ssh://git@github.com/mingdengink/manager.git", []options{{"manager", "main"}}, true},
		{"server-v1.2.2 manager-v1.4.30 -w", "", []options{{"server", "v1.2.2"}, {"manager", "v1.4.30"}}, true},
		{"manager-main", "", []options{{"manager", "main"}}, false},
		{"apk-v1.4.30 msix-v1.4.30 website", "", []options{{"apk", "v1.4.30"}, {"msix", "v1.4.30"}, {"website", ""}}, false},
		{"all", "", []options{{"all", "main"}}, false},
	} {
		got, watch, err := parse(strings.Fields(tc.args), func() string { return tc.remote })
		if err != nil || watch != tc.watch || !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v %v %v", tc.args, got, watch, err)
		}
	}
	for _, args := range []string{"server v1.2.2", "server main", "server/v1.2.2", "server-v1.2", "server-", "--typo", "unknown", "all-v1.2.3", "all server", "manager-v1.0.0 apk", "server server-v1.2.3", "v1.2.3 manager"} {
		if _, _, err := parse(strings.Fields(args), func() string { return "git@github.com:mingdengink/server.git" }); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
	for _, url := range []string{"", "https://github.com/other/server.git", "https://github.com/mingdengink/release.git", "https://github.com.evil/mingdengink/server.git"} {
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
	err := a.batch(context.Background(), []options{{"server", "v1.2.2"}, {"website", "main"}, {"manager", "v1.4.30"}}, true, 0)
	if watched.Load() != 2 || err == nil || !strings.Contains(err.Error(), "manager-v1.4.30") || !strings.Contains(err.Error(), "website-main") {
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
					if json.NewDecoder(r.Body).Decode(&body) != nil || body.Ref != "main" || len(body.Inputs) != 2 || body.Inputs["project"] != "server" || body.Inputs["source"] != "v1.2.2" {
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
			run, err := a.dispatch(context.Background(), options{"server", "v1.2.2"})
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
		_, err := a.dispatch(context.Background(), options{"manager", "main"})
		s.Close()
		if err == nil {
			t.Errorf("unexpected success %d", code)
		}
	}
}
