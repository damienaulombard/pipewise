// Package gitlab is a minimal GitLab API client: it fetches the merged CI
// configuration of a project, and the two project settings lint --fix needs.
package gitlab

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Client talks to one GitLab instance.
type Client struct {
	// BaseURL is the instance, such as https://gitlab.com.
	BaseURL string
	// Token is a personal, project or group access token. It is sent in the
	// PRIVATE-TOKEN header and never written anywhere else.
	Token     string
	UserAgent string
	HTTP      *http.Client
}

// Lint is GitLab's answer about a project's configuration.
type Lint struct {
	Valid      bool     `json:"valid"`
	Errors     []string `json:"errors"`
	Warnings   []string `json:"warnings"`
	MergedYAML string   `json:"merged_yaml"`
}

// StatusError is a response GitLab answered with an error status.
type StatusError struct {
	Status  int
	Message string
}

func (e *StatusError) Error() string {
	var hint string
	switch e.Status {
	case http.StatusUnauthorized, http.StatusForbidden:
		hint = "check GITLAB_TOKEN: it is missing, expired, or cannot read this project's CI configuration"
	case http.StatusNotFound:
		hint = "the project or the ref does not exist, or the token cannot see it"
	default:
		hint = "unexpected answer"
	}
	msg := fmt.Sprintf("GitLab answered %d: %s", e.Status, hint)
	if e.Message != "" {
		msg += " (" + e.Message + ")"
	}
	return msg
}

// MergedConfig returns the configuration of project, a path such as
// "group/app" or a numeric id, with every include expanded. ref is the
// branch, tag or commit to read it from; empty means the head of the
// default branch.
func (c *Client) MergedConfig(ctx context.Context, project, ref string) (*Lint, error) {
	var query url.Values
	if ref != "" {
		query = url.Values{"content_ref": {ref}}
	}
	status, body, err := c.get(ctx, "projects/"+url.PathEscape(project)+"/ci/lint", query)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		var e struct {
			Message any `json:"message"`
		}
		_ = json.Unmarshal(body, &e) // the message is a hint; a body that is not JSON has none
		se := &StatusError{Status: status}
		if e.Message != nil {
			se.Message = fmt.Sprint(e.Message)
		}
		return nil, se
	}
	var lint Lint
	if err := json.Unmarshal(body, &lint); err != nil {
		return nil, fmt.Errorf("read GitLab's answer: %w", err)
	}
	return &lint, nil
}

// get sends a GET to path, under /api/v4/ and already escaped, and returns
// the status and the body of the answer. The error is one of building the
// request, reaching GitLab or reading its answer, never a status.
func (c *Client) get(ctx context.Context, path string, query url.Values) (int, []byte, error) {
	u := strings.TrimRight(c.BaseURL, "/") + "/api/v4/" + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, nil, fmt.Errorf("build the request: %w", err)
	}
	if c.Token != "" {
		req.Header.Set("PRIVATE-TOKEN", c.Token)
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("reach GitLab: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, fmt.Errorf("read GitLab's answer: %w", err)
	}
	return resp.StatusCode, body, nil
}

// Setting is a project setting as the flags of lint --fix take it.
type Setting string

// The values of a Setting.
const (
	True    Setting = "true"
	False   Setting = "false"
	Unknown Setting = "unknown"
)

// FixSettings are the two project settings under which lint --fix rewrites
// a redundant-job finding.
type FixSettings struct {
	// MergedResultsPipelines is merge_pipelines_enabled of the project.
	MergedResultsPipelines Setting
	// ProtectedDefaultBranch is whether the default branch refuses direct
	// pushes: protected, with No one allowed to push.
	ProtectedDefaultBranch Setting
}

// FixSettings reads both settings of project, as MergedConfig names it.
// It never fails: what GitLab does not answer, or answers in an unexpected
// way, is Unknown, and each setting is read independently of the other.
func (c *Client) FixSettings(ctx context.Context, project string) FixSettings {
	s := FixSettings{Unknown, Unknown}
	base := "projects/" + url.PathEscape(project)
	status, body, err := c.get(ctx, base, nil)
	if err != nil || status != http.StatusOK {
		return s
	}
	var p map[string]json.RawMessage
	if json.Unmarshal(body, &p) != nil {
		return s
	}
	var merged *bool
	if json.Unmarshal(p["merge_pipelines_enabled"], &merged) == nil && merged != nil {
		s.MergedResultsPipelines = False
		if *merged {
			s.MergedResultsPipelines = True
		}
	}
	var branch string
	if json.Unmarshal(p["default_branch"], &branch) == nil && branch != "" {
		s.ProtectedDefaultBranch = c.refusesPushes(ctx, base+"/protected_branches/"+url.PathEscape(branch))
	}
	return s
}

// refusesPushes reads a protected branch at path: True when every push
// access level is No one, False when the branch is not protected (404) or
// someone may push to it, Unknown otherwise.
func (c *Client) refusesPushes(ctx context.Context, path string) Setting {
	status, body, err := c.get(ctx, path, nil)
	switch {
	case err != nil:
		return Unknown
	case status == http.StatusNotFound:
		return False
	case status != http.StatusOK:
		return Unknown
	}
	var b struct {
		PushAccessLevels []struct {
			AccessLevel *int `json:"access_level"`
			UserID      *int `json:"user_id"`
			GroupID     *int `json:"group_id"`
			DeployKeyID *int `json:"deploy_key_id"`
		} `json:"push_access_levels"`
	}
	if json.Unmarshal(body, &b) != nil || len(b.PushAccessLevels) == 0 {
		return Unknown
	}
	for _, l := range b.PushAccessLevels {
		if l.AccessLevel == nil || *l.AccessLevel != 0 || l.UserID != nil || l.GroupID != nil || l.DeployKeyID != nil {
			return False
		}
	}
	return True
}

// Flags is the line fetch prints for lint --fix, such as
// "lint --fix flags: --merged-results-pipelines=true --protected-default-branch=false".
func (s FixSettings) Flags() string {
	line := "lint --fix flags: --merged-results-pipelines=" + string(s.MergedResultsPipelines) +
		" --protected-default-branch=" + string(s.ProtectedDefaultBranch)
	if s.MergedResultsPipelines == Unknown || s.ProtectedDefaultBranch == Unknown {
		line += " (unknown: set it by hand, see lint --help)"
	}
	return line
}
