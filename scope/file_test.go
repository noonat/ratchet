package scope_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/scope"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return content
}

// problems returns each problem of the content as "line: message".
func problems(t *testing.T, content []byte, role scope.Role) []string {
	t.Helper()
	_, found, err := scope.Parse(content, role)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, p := range found {
		lines = append(lines, fmt.Sprintf("%d: %s", p.Line, p.Message))
	}
	return lines
}

func ptr(n int) *int { return &n }

func TestEveryKeyIsRead(t *testing.T) {
	t.Parallel()

	file, found, err := scope.Parse(fixture(t, "every_key.json"), scope.RoleShared)
	if err != nil || len(found) > 0 {
		t.Fatal(err, found)
	}
	want := &scope.File{
		Version: 1,
		Workspace: &scope.WorkspaceObject{
			Repos: []scope.Entry{{
				Name: "web",
				Path: "web",
				Line: 4,
			}, {
				Name: "api",
				Path: "../api",
				Line: 4,
			}},
			Plans: []scope.Entry{{
				Path: "plans",
				Line: 5,
			}, {
				Path: "/srv/plans",
				Line: 5,
			}},
			Logs: scope.Entry{Path: "logs", Line: 6}, LogDays: ptr(0), Name: "shop",
			Commits: scope.CommitsAgent, Approval: scope.ApprovalEyeball,
			Run: scope.RunLimits{
				Attempts: ptr(1), Operations: ptr(2), Silence: 90 * time.Second, RepeatWarn: ptr(3),
				RepeatStop: ptr(4), TransportRetries: ptr(0), Context: ptr(5),
			},
		},
		Repository: &scope.Repository{
			Setup: []string{"npm ci", "make gen"}, Timeout: 10 * time.Minute, Image: "golang:1.26", Network: true,
		},
	}
	if !reflect.DeepEqual(file, want) {
		t.Errorf("got %+v\nworkspace %+v\nrepository %+v", file, file.Workspace, file.Repository)
	}

	user, found, err := scope.Parse([]byte(`{"version": 1, "defaults": {"commits": "user", "approval": "none"}}`), scope.RoleUser)
	if err != nil || len(found) > 0 {
		t.Fatal(err, found)
	}
	if want := (&scope.Defaults{Commits: scope.CommitsUser, Approval: scope.ApprovalNone}); !reflect.DeepEqual(user.Defaults, want) {
		t.Errorf("got %+v", user.Defaults)
	}
}

func TestEveryProblemOfAFileIsReported(t *testing.T) {
	t.Parallel()

	got := problems(t, fixture(t, "many_problems.json"), scope.RoleShared)
	want := []string{
		`5: "workspace.repos.api" has to be a string, not 3`,
		`6: "workspace.repos" has a repository with no name`,
		`7: "workspace.repos" maps "api" twice, first at line 5; remove one`,
		`9: "workspace.plans" has to be a list, not "plans"`,
		`10: "workspace.logs" is empty`,
		`11: "workspace.log_days" has to be a whole number from 0 to 100000, not -1`,
		`12: "workspace.name" has no value; give it one or remove the key`,
		`13: "workspace.commits" has to be "user" or "agent", not "Agent"`,
		`14: "workspace.run.attempts" has to be a whole number from 1 to 1000000000, not 0`,
		`14: "workspace.run.silence" has to be a time above zero with its unit, such as "90s" or "10m", not 15`,
		`14: "workspace.run" has the key "attempts" twice, first at line 14; remove one`,
		`15: "workspace.approval" has to be "eyeball" or "none", not true`,
		`16: "workspace" has an unknown key "Repos"; the nearest known key is "repos"`,
		`19: "repository.setup" has to be a list, not "npm ci"`,
		`20: "repository.timeout" has to be a time above zero with its unit, such as "90s" or "10m", not "5"`,
		`21: "repository.image" has to be a string, not a list`,
		`22: "repository.network" has to be true or false, not "true"`,
		`24: "defaults" is allowed only in the user's file; set the value in "workspace", or move "defaults" to that file`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestRefusedContent(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-4/4")
	testutil.Covers(t, "DIS-4/5")
	testutil.Covers(t, "DIS-4/6")
	testutil.Covers(t, "DIS-4/9")

	const userOnlyPrefix = `1: the user's file holds only "version" and "defaults"; move `
	for _, test := range []struct {
		content string
		role    scope.Role
		want    []string
	}{
		{
			content: `{"version": 1, "workspace": {"repo": {}}}`,
			role:    scope.RoleShared,
			want:    []string{`1: "workspace" has an unknown key "repo"; the nearest known key is "repos"`},
		},
		{
			content: `{"version": 1, "setup": ["npm ci"]}`,
			role:    scope.RoleShared,
			want:    []string{`1: the file has an unknown key "setup"; it belongs in "repository"`},
		},
		{
			content: `{"version": 1, "workspace": {"version": 1}}`,
			role:    scope.RoleShared,
			want:    []string{`1: "workspace" has an unknown key "version"; it belongs at the top level of the file`},
		},
		{
			content: `{"version": 1, "workspace": {"attempts": 1}}`,
			role:    scope.RoleShared,
			want:    []string{`1: "workspace" has an unknown key "attempts"; it belongs in "workspace.run"`},
		},
		{
			content: `{"version": 1, "commits": "user"}`,
			role:    scope.RoleShared,
			want:    []string{`1: the file has an unknown key "commits"; it belongs in "workspace"`},
		},
		{
			content: `{"version": 1, "commits": "user"}`,
			role:    scope.RoleUser,
			want:    []string{`1: the file has an unknown key "commits"; it belongs in "defaults"`},
		},
		// A key of an object that the user's file cannot hold is not offered.
		{
			content: `{"version": 1, "defaults": {"plans": []}}`,
			role:    scope.RoleUser,
			want:    []string{`1: "defaults" has an unknown key "plans"; the nearest known key is "commits"`},
		},
		{
			content: `{"version": 1, "zzzzzzzzzzzzzzzzzzzz": 1}`,
			role:    scope.RoleShared,
			want:    []string{`1: the file has an unknown key "zzzzzzzzzzzzzzzzzzzz"; the nearest known key is "version"`},
		},
		{
			content: `{"version": 1, "": 1}`,
			role:    scope.RoleShared,
			want:    []string{`1: the file has an unknown key ""; the nearest known key is "version"`},
		},

		{
			content: `{"version": 2}`,
			role:    scope.RoleShared,
			want:    []string{`1: "version" is 2, and the newest that this Ratchet supports is 1; install a newer Ratchet`},
		},
		{
			content: `{"version": 1, "repository": {"timeout": "0s"}}`,
			role:    scope.RoleShared,
			want: []string{
				`1: "repository.timeout" has to be a time above zero with its unit, such as "90s" or "10m", not "0s"`,
			},
		},
		// Problems are in the order of their lines, though the version is read
		// first.
		{
			content: "{\"version\": 1, \"a\": 1,\n\"version\": 1}",
			role:    scope.RoleShared,
			want: []string{
				`1: the file has an unknown key "a"; the nearest known key is "version"`,
				`2: the file has the key "version" twice, first at line 1; remove one`,
			},
		},
		{
			content: "{\"zzzzzzzzzz\": 1,\n\"version\": 0}",
			role:    scope.RoleShared,
			want: []string{
				`1: the file has an unknown key "zzzzzzzzzz"; the nearest known key is "version"`,
				`2: "version" has to be the number 1, not 0`,
			},
		},
		{
			content: `{"version": 1, "workspace": {"log_days": 100001, "run": {"context": 1000000001}}}`,
			role:    scope.RoleShared,
			want: []string{
				`1: "workspace.log_days" has to be a whole number from 0 to 100000, not 100001`,
				`1: "workspace.run.context" has to be a whole number from 1 to 1000000000, not 1000000001`,
			},
		},
		// A newer format can have other keys, so only its version is reported.
		{
			content: "{\"other\": 1,\n\"version\": 99999999999999999999}",
			role:    scope.RoleShared,
			want:    []string{`2: "version" is 99999999999999999999, and the newest that this Ratchet supports is 1; install a newer Ratchet`},
		},
		{
			content: `{"version": 0}`,
			role:    scope.RoleShared,
			want:    []string{`1: "version" has to be the number 1, not 0`},
		},
		{
			content: `{"version": -1}`,
			role:    scope.RoleShared,
			want:    []string{`1: "version" has to be the number 1, not -1`},
		},
		{
			content: `{"version": 1.0}`,
			role:    scope.RoleShared,
			want:    []string{`1: "version" has to be the number 1, not 1.0`},
		},
		{
			content: `{"version": 2e0}`,
			role:    scope.RoleShared,
			want:    []string{`1: "version" has to be the number 1, not 2e0`},
		},
		{
			content: `{"version": "1"}`,
			role:    scope.RoleShared,
			want:    []string{`1: "version" has to be the number 1, not "1"`},
		},
		{
			content: `{"version": null}`,
			role:    scope.RoleShared,
			want:    []string{`1: "version" has to be the number 1, not null`},
		},
		// A newer version is reported alone, whatever else is wrong.
		{
			content: `{"version": 2, "workspace": {"name": "\u0000"}}`,
			role:    scope.RoleShared,
			want:    []string{`1: "version" is 2, and the newest that this Ratchet supports is 1; install a newer Ratchet`},
		},
		// U+FFFD is text like any other, written as it is or escaped.
		{
			content: "{\"version\": 1, \"workspace\": {\"name\": \"a\ufffd \\ufffd \\ud83d\\ude00 \\\\ud800\"}}",
			role:    scope.RoleShared,
			want:    nil,
		},
		{
			content: `{"version": 1, "workspace": {"name": "\udc00"}}`,
			role:    scope.RoleShared,
			want:    []string{`1: a string holds NUL or half of a surrogate pair`},
		},
		{
			content: `{"version": 1, "workspace": {"name": "\ud800\ud800"}}`,
			role:    scope.RoleShared,
			want:    []string{`1: a string holds NUL or half of a surrogate pair`},
		},
		{
			content: `{"version": 1, "workspace": {"name": "\u0000", "commits": 1}}`,
			role:    scope.RoleShared,
			want: []string{
				`1: a string holds NUL or half of a surrogate pair`,
				`1: "workspace.commits" has to be "user" or "agent", not 1`,
			},
		},
		// A key is not sent to a place that refuses it too.
		{
			content: `{"version": 1, "workspace": {"defaults": {}}}`,
			role:    scope.RoleShared,
			want:    []string{`1: "workspace" has an unknown key "defaults"; it belongs in the user's ratchet.json`},
		},
		{
			content: `{"version": 1, "defaults": {"workspace": {}}}`,
			role:    scope.RoleUser,
			want:    []string{`1: "defaults" has an unknown key "workspace"; it belongs in a workspace's ratchet.json`},
		},
		{
			content: `{"version": 1, "defaults": {"repository": {}}}`,
			role:    scope.RoleUser,
			want:    []string{`1: "defaults" has an unknown key "repository"; it belongs in the ratchet.json at a repository's root`},
		},
		{
			content: `{"version": 1, "workspace": {"log_days": -0, "run": {"transport_retries": -0}}}`,
			role:    scope.RoleShared,
			want: []string{
				`1: "workspace.log_days" has to be a whole number from 0 to 100000, not -0`,
				`1: "workspace.run.transport_retries" has to be a whole number from 0 to 1000000000, not -0`,
			},
		},
		{
			content: `{"Version": 1}`,
			role:    scope.RoleShared,
			want: []string{
				`1: the file has no "version" key; add "version": 1`,
				`1: the file has an unknown key "Version"; the nearest known key is "version"`,
			},
		},
		{
			content: `{}`,
			role:    scope.RoleShared,
			want:    []string{`1: the file has no "version" key; add "version": 1`},
		},
		{
			content: `{"version": 1, "version": 2}`,
			role:    scope.RoleShared,
			want:    []string{`1: the file has the key "version" twice, first at line 1; remove one`},
		},

		{
			content: `{"version": 1, "defaults": {}}`,
			role:    scope.RoleShared,
			want: []string{
				`1: "defaults" is allowed only in the user's file; set the value in "workspace", or move "defaults" to that file`,
			},
		},
		{
			content: `{"version": 1, "workspace": {}}`,
			role:    scope.RoleUser,
			want:    []string{userOnlyPrefix + `"workspace" to a workspace's ratchet.json`},
		},
		{
			content: `{"version": 1, "repository": {}}`,
			role:    scope.RoleUser,
			want:    []string{userOnlyPrefix + `"repository" to the ratchet.json at a repository's root`},
		},

		{
			content: `[1]`,
			role:    scope.RoleShared,
			want:    []string{`1: the file has to hold an object, not a list`},
		},
		{
			content: `null`,
			role:    scope.RoleShared,
			want:    []string{`1: the file has to hold an object, not null`},
		},
		{
			content: `{"version": 1, "workspace": []}`,
			role:    scope.RoleShared,
			want:    []string{`1: "workspace" has to be an object, not a list`},
		},
		{
			content: ``,
			role:    scope.RoleShared,
			want:    []string{`1: the file is not valid JSON: unexpected end of JSON input`},
		},
		{
			content: "{\"version\": 1}\n{}",
			role:    scope.RoleShared,
			want:    []string{`2: the file is not valid JSON: invalid character '{' after top-level value`},
		},
		{
			content: "{\"version\": 1,\n}\n",
			role:    scope.RoleShared,
			want:    []string{`2: the file is not valid JSON: invalid character '}' looking for beginning of object key string`},
		},
		{
			content: "{\n\"version\": 1\n",
			role:    scope.RoleShared,
			want:    []string{`2: the file is not valid JSON: unexpected end of JSON input`},
		},
		{
			content: "\ufeff{\"version\": 1}",
			role:    scope.RoleShared,
			want:    []string{`1: the file starts with a byte order mark; save it as UTF-8 without one`},
		},
		{
			content: "{\"version\": 1,\n\"workspace\": {\"name\": \"a\xff\"}}",
			role:    scope.RoleShared,
			want:    []string{`2: the line is not valid UTF-8 text`},
		},
		{
			content: "{\"version\": 1,\n\"workspace\": {\"name\": \"a\\ud800\"}}",
			role:    scope.RoleShared,
			want:    []string{`2: a string holds NUL or half of a surrogate pair`},
		},
		{
			content: `{"version": 1, "workspace": {"repos": {"a\u0000": "x"}}}`,
			role:    scope.RoleShared,
			want:    []string{`1: a string holds NUL or half of a surrogate pair`},
		},
		{
			content: strings.Repeat("[", 100_000),
			role:    scope.RoleShared,
			want:    []string{`1: the file is not valid JSON: invalid character '[' exceeded max depth`},
		},
	} {
		if got := problems(t, []byte(test.content), test.role); !slices.Equal(got, test.want) {
			t.Errorf("%.60q as %s:\ngot  %q\nwant %q", test.content, test.role, got, test.want)
		}
	}
}

// documentedKeys reads the key tables of DIS-4 by the object that each is for,
// "" for the file's own, and the keys that the row of "run" lists.
func documentedKeys(t *testing.T) map[string][]string {
	t.Helper()
	_, after, found := strings.Cut(string(fixture(t, "../../docs/discovery.md")), "\n### DIS-4. ")
	if !found {
		t.Fatal("docs/discovery.md has no DIS-4")
	}
	section, _, _ := strings.Cut(after, "\n###")

	var (
		code   = regexp.MustCompile("`([a-z_]+)`")
		header = regexp.MustCompile("^\\| Key(?: in `([a-z]+)`)? +\\|")
		tables = map[string][]string{}
		object string
		in     bool
	)
	for line := range strings.Lines(section) {
		if m := header.FindStringSubmatch(line); m != nil {
			object, in = m[1], true
			continue
		}
		in = in && strings.HasPrefix(line, "|")
		if !in {
			continue
		}
		cells := strings.Split(line, "|")
		for _, m := range code.FindAllStringSubmatch(cells[1], -1) {
			tables[object] = append(tables[object], m[1])
			if m[1] == "run" {
				list, _, _ := strings.Cut(cells[2], ". See")
				for _, k := range code.FindAllStringSubmatch(list, -1) {
					tables["run"] = append(tables["run"], k[1])
				}
			}
		}
	}
	return tables
}

func TestTheParserAllowsTheDocumentedKeys(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "DIS-4/7")

	documented, allowed := documentedKeys(t), scope.KeyTables()
	// The floors fail a pattern that stopped matching (ENG-10).
	for object, floor := range map[string]int{"": 4, "workspace": 8, "run": 7, "repository": 4, "defaults": 2} {
		if len(documented[object]) < floor {
			t.Errorf("found the keys %q of %q, want at least %d", documented[object], object, floor)
		}
	}
	for _, keys := range []map[string][]string{documented, allowed} {
		for _, names := range keys {
			slices.Sort(names)
		}
	}
	if !reflect.DeepEqual(documented, allowed) {
		t.Errorf("DIS-4 has %v\nthe parser allows %v", documented, allowed)
	}
}
