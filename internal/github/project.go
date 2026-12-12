// Package github supplies the optional GitHub.com adapter. A local review link
// is never a host or an API endpoint. Resolve it to validated coordinates first.
package github

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var (
	projectName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]{0,38}/[a-zA-Z0-9._-]{1,100}$`)
	objectID    = regexp.MustCompile(`^[a-f0-9]{40}$`)
)

func ValidProject(name string) bool {
	_, repo, _ := strings.Cut(name, "/")
	return projectName.MatchString(name) && strings.Trim(repo, ".") != ""
}

// Project recognizes ordinary clone URLs without storing credentials or
// treating a host alias as an authorization to publish to GitHub.com.
func Project(remote string) (string, error) {
	for _, prefix := range []string{"https://github.com/", "git@github.com:", "ssh://git@github.com/"} {
		if strings.HasPrefix(remote, prefix) {
			name := strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(remote, prefix), "/"), ".git")
			if ValidProject(name) {
				return name, nil
			}
		}
	}
	return "", fmt.Errorf("choose a project with a GitHub.com origin using HTTPS or SSH")
}

type Reference struct {
	Project string
	Number  int
}

func (ref Reference) URL() string {
	return fmt.Sprintf("https://github.com/%s/pull/%d", ref.Project, ref.Number)
}

func ParseLink(raw string) (Reference, error) {
	u, err := url.Parse(raw)
	if err == nil && u.Scheme == "https" && strings.EqualFold(u.Host, "github.com") && u.User == nil && u.RawPath == "" {
		parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(u.Path, "/"), "/"), "/")
		if len(parts) == 4 && parts[2] == "pull" {
			n, err := strconv.ParseInt(parts[3], 10, 32)
			project := parts[0] + "/" + parts[1]
			if err == nil && n > 0 && strconv.FormatInt(n, 10) == parts[3] && ValidProject(project) {
				return Reference{project, int(n)}, nil
			}
		}
	}
	return Reference{}, fmt.Errorf("use a GitHub pull request link like https://github.com/owner/project/pull/42")
}
