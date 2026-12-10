package gitlab

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const token = "glpat-secret-token-0123456789"

type request struct {
	path, query, token, userAgent string
}

// server answers every request with status and body, and records it.
func server(t *testing.T, status int, body string) (*Client, *request) {
	t.Helper()
	got := &request{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*got = request{r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("PRIVATE-TOKEN"), r.Header.Get("User-Agent")}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return &Client{BaseURL: s.URL + "/", Token: token, UserAgent: "pipewise/test", HTTP: s.Client()}, got
}

func TestMergedConfig(t *testing.T) {
	c, got := server(t, http.StatusOK,
		`{"valid": true, "errors": [], "warnings": ["jobs:x uses only"], "merged_yaml": "lint:\n  script: [x]\n"}`)
	lint, err := c.MergedConfig(context.Background(), "group/sub/app", "release/1.0")
	if err != nil {
		t.Fatal(err)
	}
	if got.path != "/api/v4/projects/group%2Fsub%2Fapp/ci/lint" {
		t.Errorf("path = %s", got.path)
	}
	if got.query != "content_ref=release%2F1.0" {
		t.Errorf("query = %s", got.query)
	}
	if got.token != token || got.userAgent != "pipewise/test" {
		t.Errorf("headers: token %q, user agent %q", got.token, got.userAgent)
	}
	if !lint.Valid || lint.MergedYAML != "lint:\n  script: [x]\n" || len(lint.Warnings) != 1 {
		t.Errorf("lint = %+v", lint)
	}
}

func TestMergedConfigDefaults(t *testing.T) {
	c, got := server(t, http.StatusOK, `{"valid": true, "merged_yaml": ""}`)
	c.Token = ""
	if _, err := c.MergedConfig(context.Background(), "42", ""); err != nil {
		t.Fatal(err)
	}
	// A numeric id as is, no content_ref, no token header.
	if got.path != "/api/v4/projects/42/ci/lint" || got.query != "" || got.token != "" {
		t.Errorf("request = %+v", got)
	}
}

func TestMergedConfigErrors(t *testing.T) {
	tests := []struct {
		status int
		body   string
		want   string
	}{
		{401, `{"message": "401 Unauthorized"}`, "GitLab answered 401: check GITLAB_TOKEN: it is missing, expired, or cannot read this project's CI configuration (401 Unauthorized)"},
		{403, `{"message": "403 Forbidden"}`, "GitLab answered 403: check GITLAB_TOKEN"},
		{404, `{"message": "404 Project Not Found"}`, "GitLab answered 404: the project or the ref does not exist, or the token cannot see it (404 Project Not Found)"},
		{500, `<html>oops</html>`, "GitLab answered 500: unexpected answer"},
		{502, `{"message": {"base": ["upstream"]}}`, "GitLab answered 502: unexpected answer (map[base:[upstream]])"},
		{200, `not json`, "read GitLab's answer"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			c, _ := server(t, tt.status, tt.body)
			_, err := c.MergedConfig(context.Background(), "group/app", "")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
			if strings.Contains(err.Error(), token) {
				t.Error("the token appears in the error")
			}
			var se *StatusError
			if tt.status != 200 && (!errors.As(err, &se) || se.Status != tt.status) {
				t.Errorf("error is not a StatusError %d: %v", tt.status, err)
			}
		})
	}
}

func TestMergedConfigUnreachable(t *testing.T) {
	c, _ := server(t, 200, "")
	s := httptest.NewServer(http.NotFoundHandler())
	s.Close() // nothing listens there any more
	c.BaseURL = s.URL
	_, err := c.MergedConfig(context.Background(), "group/app", "")
	if err == nil || !strings.HasPrefix(err.Error(), "reach GitLab:") || strings.Contains(err.Error(), token) {
		t.Errorf("error = %v", err)
	}
}

func TestMergedConfigBadURL(t *testing.T) {
	c := &Client{BaseURL: "http://bad host", HTTP: http.DefaultClient}
	if _, err := c.MergedConfig(context.Background(), "group/app", ""); err == nil || !strings.HasPrefix(err.Error(), "build the request:") {
		t.Errorf("error = %v", err)
	}
}

type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, errors.New("connection reset") }
func (failingBody) Close() error             { return nil }

type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: failingBody{}, Header: http.Header{}}, nil
}

func TestMergedConfigBodyError(t *testing.T) {
	c := &Client{BaseURL: "https://gitlab.example", HTTP: &http.Client{Transport: failingTransport{}}}
	if _, err := c.MergedConfig(context.Background(), "group/app", ""); err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Errorf("error = %v", err)
	}
}

// route is the status and body a fake GitLab answers on one escaped path.
type route struct {
	status int
	body   string
}

// routes answers each escaped path with its route, 404 elsewhere, and
// records the paths and tokens it was asked for.
func routes(t *testing.T, r map[string]route) (*Client, *[]request) {
	t.Helper()
	var got []request
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		got = append(got, request{req.URL.EscapedPath(), req.URL.RawQuery, req.Header.Get("PRIVATE-TOKEN"), req.Header.Get("User-Agent")})
		rt, ok := r[req.URL.EscapedPath()]
		if !ok {
			rt = route{http.StatusNotFound, `{"message": "404 Not Found"}`}
		}
		w.WriteHeader(rt.status)
		_, _ = w.Write([]byte(rt.body))
	}))
	t.Cleanup(s.Close)
	return &Client{BaseURL: s.URL + "/", Token: token, UserAgent: "pipewise/test", HTTP: s.Client()}, &got
}

const (
	projectPath   = "/api/v4/projects/group%2Fapp"
	protectedPath = projectPath + "/protected_branches/main"
	mergeOnly     = `{"name": "main", "push_access_levels": [{"access_level": 0, "access_level_description": "No one"}]}`
)

func TestFixSettings(t *testing.T) {
	ok := func(body string) route { return route{http.StatusOK, body} }
	project := ok(`{"id": 1, "merge_pipelines_enabled": true, "default_branch": "main"}`)
	tests := []struct {
		name               string
		project, protected route
		merged, protect    Setting
	}{
		{"both true", project, ok(mergeOnly), True, True},
		{"merged results off", ok(`{"merge_pipelines_enabled": false, "default_branch": "main"}`), ok(mergeOnly), False, True},
		{"default branch not protected", project, route{http.StatusNotFound, `{"message": "404 Not found"}`}, True, False},
		{"maintainers may push", project, ok(`{"push_access_levels": [{"access_level": 40}]}`), True, False},
		{"one user may push", project, ok(`{"push_access_levels": [{"access_level": 0}, {"access_level": null, "user_id": 7}]}`), True, False},
		{"one group may push", project, ok(`{"push_access_levels": [{"access_level": 0, "group_id": 3}]}`), True, False},
		{"one deploy key may push", project, ok(`{"push_access_levels": [{"access_level": 0, "deploy_key_id": 5}]}`), True, False},
		{"no push access level", project, ok(`{"push_access_levels": []}`), True, Unknown},
		{"push access levels missing", project, ok(`{"name": "main"}`), True, Unknown},
		{"protected branch not JSON", project, ok(`<html>`), True, Unknown},
		{"protected branch 401", project, route{http.StatusUnauthorized, ``}, True, Unknown},
		{"protected branch 403", project, route{http.StatusForbidden, `{"message": "403 Forbidden"}`}, True, Unknown},
		{"protected branch 502", project, route{http.StatusBadGateway, ``}, True, Unknown},
		{"project 401", route{http.StatusUnauthorized, `{"message": "401 Unauthorized"}`}, ok(mergeOnly), Unknown, Unknown},
		{"project 403", route{http.StatusForbidden, `{"message": "403 Forbidden"}`}, ok(mergeOnly), Unknown, Unknown},
		{"project 404", route{http.StatusNotFound, `{"message": "404 Project Not Found"}`}, ok(mergeOnly), Unknown, Unknown},
		{"project 500", route{http.StatusInternalServerError, `oops`}, ok(mergeOnly), Unknown, Unknown},
		{"project not JSON", ok(`not json`), ok(mergeOnly), Unknown, Unknown},
		{"merge_pipelines_enabled missing", ok(`{"default_branch": "main"}`), ok(mergeOnly), Unknown, True},
		{"merge_pipelines_enabled null", ok(`{"merge_pipelines_enabled": null, "default_branch": "main"}`), ok(mergeOnly), Unknown, True},
		{"merge_pipelines_enabled not a boolean", ok(`{"merge_pipelines_enabled": "yes", "default_branch": "main"}`), ok(mergeOnly), Unknown, True},
		{"default_branch empty", ok(`{"merge_pipelines_enabled": true, "default_branch": ""}`), ok(mergeOnly), True, Unknown},
		{"default_branch missing", ok(`{"merge_pipelines_enabled": true}`), ok(mergeOnly), True, Unknown},
		{"default_branch null", ok(`{"merge_pipelines_enabled": true, "default_branch": null}`), ok(mergeOnly), True, Unknown},
		{"default_branch not a string", ok(`{"merge_pipelines_enabled": true, "default_branch": 3}`), ok(mergeOnly), True, Unknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, got := routes(t, map[string]route{projectPath: tt.project, protectedPath: tt.protected})
			s := c.FixSettings(context.Background(), "group/app")
			if s.MergedResultsPipelines != tt.merged || s.ProtectedDefaultBranch != tt.protect {
				t.Errorf("settings = %+v, want %s/%s", s, tt.merged, tt.protect)
			}
			for _, r := range *got {
				if r.token != token || r.userAgent != "pipewise/test" {
					t.Errorf("headers on %s: token %q, user agent %q", r.path, r.token, r.userAgent)
				}
			}
		})
	}
}

func TestFixSettingsEscapesPaths(t *testing.T) {
	const p = "/api/v4/projects/group%2Fsub%2Fapp"
	c, got := routes(t, map[string]route{
		p: {http.StatusOK, `{"merge_pipelines_enabled": true, "default_branch": "release/1.x #2"}`},
		p + "/protected_branches/release%2F1.x%20%232": {http.StatusOK, mergeOnly},
	})
	s := c.FixSettings(context.Background(), "group/sub/app")
	if s != (FixSettings{True, True}) {
		t.Errorf("settings = %+v; requests %+v", s, *got)
	}
	if len(*got) != 2 || (*got)[0].path != p || (*got)[1].query != "" {
		t.Errorf("requests = %+v", *got)
	}
}

func TestFixSettingsUnreachable(t *testing.T) {
	s := httptest.NewServer(http.NotFoundHandler())
	s.Close() // nothing listens there any more
	c := &Client{BaseURL: s.URL, HTTP: http.DefaultClient}
	if got := c.FixSettings(context.Background(), "group/app"); got != (FixSettings{Unknown, Unknown}) {
		t.Errorf("settings = %+v", got)
	}
}

// branchUnreachable answers the project, and fails the protected branch
// request as a dropped connection would.
type branchUnreachable struct{}

func (branchUnreachable) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.Contains(r.URL.Path, "protected_branches") {
		return nil, errors.New("connection refused")
	}
	return &http.Response{StatusCode: 200, Header: http.Header{},
		Body: io.NopCloser(strings.NewReader(`{"merge_pipelines_enabled": true, "default_branch": "main"}`))}, nil
}

func TestFixSettingsBranchUnreachable(t *testing.T) {
	c := &Client{BaseURL: "https://gitlab.example", HTTP: &http.Client{Transport: branchUnreachable{}}}
	if got := c.FixSettings(context.Background(), "group/app"); got != (FixSettings{True, Unknown}) {
		t.Errorf("settings = %+v", got)
	}
}

func TestFixSettingsBodyError(t *testing.T) {
	c := &Client{BaseURL: "https://gitlab.example", HTTP: &http.Client{Transport: failingTransport{}}}
	if got := c.FixSettings(context.Background(), "group/app"); got != (FixSettings{Unknown, Unknown}) {
		t.Errorf("settings = %+v", got)
	}
}

func TestFixSettingsLine(t *testing.T) {
	tests := []struct {
		s    FixSettings
		want string
	}{
		{FixSettings{True, True}, "lint --fix flags: --merged-results-pipelines=true --protected-default-branch=true"},
		{FixSettings{True, False}, "lint --fix flags: --merged-results-pipelines=true --protected-default-branch=false"},
		{FixSettings{Unknown, True}, "lint --fix flags: --merged-results-pipelines=unknown --protected-default-branch=true (unknown: set it by hand, see lint --help)"},
		{FixSettings{False, Unknown}, "lint --fix flags: --merged-results-pipelines=false --protected-default-branch=unknown (unknown: set it by hand, see lint --help)"},
		{FixSettings{Unknown, Unknown}, "lint --fix flags: --merged-results-pipelines=unknown --protected-default-branch=unknown (unknown: set it by hand, see lint --help)"},
	}
	for _, tt := range tests {
		if got := tt.s.Flags(); got != tt.want {
			t.Errorf("%+v: %q, want %q", tt.s, got, tt.want)
		}
	}
}
