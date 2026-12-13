package core

import (
	"errors"
	"strings"
	"testing"
)

func TestNotesWithCommits(t *testing.T) {
	link := "**Full Changelog**: https://github.com/phpandrew/IRChatterbox/compare/v0.8.6...v0.8.7"
	var asked string
	compare := func(base, head string) ([]string, error) {
		asked = base + ".." + head
		return []string{ // oldest first, as GitHub returns them
			"Added option to sync accounts\n\n- Off by default\nAsks first\n\nCo-authored-by: Someone <s@example.com>",
			"Bump vite from 8.4.0 to 8.4.1 in /source/frontend in the npm-minor group",
			"Merge pull request #28 from phpandrew/dependabot/npm",
			"Security fixes",
			"Merge branch 'main' of https://github.com/phpandrew/IRChatterbox",
			"security fixes",
			"New features",
		}, nil
	}
	got := notesWithCommits(link, "", compare)
	want := "## What's changed\n* New features\n* security fixes\n* Added option to sync accounts\n  * Off by default\n  * Asks first\n\n### Updated components\n* Bump vite from 8.4.0 to 8.4.1\n\n" + link
	if got != want || asked != "v0.8.6..v0.8.7" {
		t.Fatalf("asked %q, got:\n%s\nwant:\n%s", asked, got, want)
	}
	// the same with GitHub's comment and empty heading around the link
	if got := notesWithCommits("<!-- Release notes generated using configuration in .github/release.yml -->\n\n## What's Changed\n\n"+link+"\n", "", compare); !strings.HasPrefix(got, "## What's changed\n* New features") {
		t.Fatalf("generated shell not filled in:\n%s", got)
	}
	// notes that say something are left alone
	for _, body := range []string{
		"## What's Changed\n* Add things by @x in https://github.com/phpandrew/IRChatterbox/pull/9\n\n" + link,
		"Hand-written notes.\n\n" + link,
	} {
		if got := notesWithCommits(body, "", compare); got != body {
			t.Errorf("changed notes that had content:\n%s", got)
		}
	}
	// nothing to go on, or GitHub unreachable: unchanged
	if got := notesWithCommits("", "", compare); got != "" {
		t.Errorf("empty body became %q", got)
	}
	if got := notesWithCommits(link, "", func(string, string) ([]string, error) { return nil, errors.New("offline") }); got != link {
		t.Errorf("a failed lookup changed the notes: %q", got)
	}
	// an update check starts from the version that's running
	notesWithCommits(link, "v0.8.2", compare)
	if asked != "v0.8.2..v0.8.7" {
		t.Errorf("update notes compared %q", asked)
	}
}
