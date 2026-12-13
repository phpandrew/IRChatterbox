package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
)

// Release notes: after an update the UI shows a "What's new" banner for the version now
// running, with the notes from its GitHub release.

type ReleaseNotes struct {
	Version   string `json:"version"`
	Name      string `json:"name"`
	Body      string `json:"body"` // GitHub-flavoured markdown, as written on the release
	URL       string `json:"url"`
	Published string `json:"published"`
	Current   string `json:"current"` // the version running now
	Error     string `json:"error,omitempty"`
}

var versionTagRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,3}$`)

// GetReleaseNotes fetches the notes for a release ("0.8.3"), or for the version running now
// when version is "". Dev builds, and versions without a release, get the latest release's.
func (a *App) GetReleaseNotes(version string) ReleaseNotes {
	if version == "" {
		version = appVersion
	}
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	rn := ReleaseNotes{Current: appVersion}
	var rel ghRelease
	var err error
	if versionTagRe.MatchString(version) {
		rel, err = fetchRelease("tags/v" + version)
		if errors.Is(err, errNoRelease) {
			rel, err = fetchRelease("latest")
		}
	} else {
		rel, err = fetchRelease("latest")
	}
	if err != nil {
		rn.Error = err.Error()
		return rn
	}
	rn.Version = strings.TrimPrefix(rel.TagName, "v")
	rn.Name = rel.Name
	rn.Body = notesWithCommits(rel.Body, "", fetchCompare)
	rn.URL = rel.HTMLURL
	rn.Published = rel.Published
	if len(rn.Body) > 64<<10 {
		rn.Body = rn.Body[:64<<10] + "\n\n…"
	}
	if !releaseURLOK(rn.URL) {
		rn.URL = "https://github.com/" + updateRepo + "/releases"
	}
	return rn
}

// DismissReleaseNotes puts the banner away for this version, or for good.
func (a *App) DismissReleaseNotes(version string, forever bool) {
	a.store.UpdateQuiet(func(c *Config) {
		c.Settings.ReleaseNotesSeen = version
		if forever {
			c.Settings.HideReleaseNotes = true
		}
	})
}

var errNoRelease = errors.New("no release found for this version")

func fetchRelease(which string) (ghRelease, error) {
	var rel ghRelease
	req, _ := http.NewRequest("GET", "https://api.github.com/repos/"+updateRepo+"/releases/"+which, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "IRChatterbox/"+appVersion)
	resp, err := updateClient.Do(req)
	if err != nil {
		return rel, fmt.Errorf("couldn't reach GitHub: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return rel, errNoRelease
	}
	if resp.StatusCode != 200 {
		return rel, fmt.Errorf("GitHub returned %s", resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel); err != nil {
		return rel, err
	}
	if rel.Draft {
		return ghRelease{}, errNoRelease
	}
	return rel, nil
}

// GitHub writes a release's notes from its merged pull requests. Work pushed straight to main
// has none, so the notes come out as just a "Full Changelog" link. Then the commits between
// the two versions are the changelog: notesWithCommits lists their subjects above the link.

var (
	compareRe    = regexp.MustCompile(`/compare/(v[0-9][0-9A-Za-z.\-]*)\.\.\.(v[0-9][0-9A-Za-z.\-]*)`)
	notesNoiseRe = regexp.MustCompile(`(?im)^\s*(\*\*full changelog\*\*.*|#+\s*what's changed\s*|<!--.*-->\s*)$`)
)

// notesWithCommits returns body, with the commit subjects added when it says nothing itself.
// compare fetches the commit messages between two tags, oldest first. The range is the one in
// the body's Full Changelog link; base, when given, starts it from an earlier tag instead.
func notesWithCommits(body, base string, compare func(base, head string) ([]string, error)) string {
	if strings.TrimSpace(notesNoiseRe.ReplaceAllString(body, "")) != "" {
		return body // someone wrote notes, or GitHub listed pull requests
	}
	m := compareRe.FindStringSubmatch(body)
	if m == nil {
		return body
	}
	if base == "" {
		base = m[1]
	}
	msgs, err := compare(base, m[2])
	if err != nil && base != m[1] {
		msgs, err = compare(m[1], m[2]) // that tag isn't on GitHub: the latest release's own changes
	}
	if err != nil {
		return body
	}
	var changes, deps []string
	seen := map[string]bool{}
	for i := len(msgs) - 1; i >= 0; i-- { // newest first
		subject := strings.TrimSpace(strings.SplitN(msgs[i], "\n", 2)[0])
		low := strings.ToLower(subject)
		if subject == "" || seen[low] || strings.HasPrefix(low, "merge ") {
			continue
		}
		seen[low] = true
		if len(subject) > 200 {
			subject = subject[:200] + "…"
		}
		if strings.HasPrefix(low, "bump ") && strings.Contains(low, " from ") {
			// "Bump vite from 8.4.0 to 8.4.1 in /source/frontend in the npm-minor group"
			if at := strings.Index(subject, " in /"); at > 0 {
				subject = subject[:at]
			}
			deps = append(deps, subject)
		} else {
			changes = append(changes, subject+commitDetails(msgs[i]))
		}
	}
	if len(changes)+len(deps) == 0 {
		return body
	}
	var b strings.Builder
	if len(changes) > 0 {
		b.WriteString("## What's changed\n")
		for _, c := range changes {
			b.WriteString("* " + c + "\n")
		}
	}
	if len(deps) > 0 {
		b.WriteString("\n### Updated components\n")
		for _, d := range deps {
			b.WriteString("* " + d + "\n")
		}
	}
	return b.String() + "\n" + strings.TrimSpace(body)
}

// commitDetails turns a commit's description (the lines under its subject) into nested list
// items, so a commit summarised as "New features" can say which ones.
func commitDetails(msg string) string {
	parts := strings.SplitN(msg, "\n", 2)
	if len(parts) < 2 {
		return ""
	}
	out, n := "", 0
	for _, line := range strings.Split(parts[1], "\n") {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-*•"))
		low := strings.ToLower(line)
		if line == "" || strings.HasPrefix(low, "co-authored-by:") || strings.HasPrefix(low, "signed-off-by:") || strings.HasPrefix(low, "claude-session:") {
			continue
		}
		if n++; n > 12 {
			break
		}
		if len(line) > 200 {
			line = line[:200] + "…"
		}
		out += "\n  * " + line
	}
	return out
}

// fetchCompare lists the commit messages between two tags, oldest first (GitHub gives at most
// 250 here; a release never has that many).
func fetchCompare(base, head string) ([]string, error) {
	req, _ := http.NewRequest("GET", "https://api.github.com/repos/"+updateRepo+"/compare/"+base+"..."+head+"?per_page=100", nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "IRChatterbox/"+appVersion)
	resp, err := updateClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub returned %s", resp.Status)
	}
	var out struct {
		Commits []struct {
			Commit struct {
				Message string `json:"message"`
			} `json:"commit"`
		} `json:"commits"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&out); err != nil {
		return nil, err
	}
	msgs := make([]string, 0, len(out.Commits))
	for _, c := range out.Commits {
		msgs = append(msgs, c.Commit.Message)
	}
	return msgs, nil
}
