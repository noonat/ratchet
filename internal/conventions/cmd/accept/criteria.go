package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/noonat/ratchet/internal/errors"
)

var (
	heading = regexp.MustCompile(`^### ([A-Z]+-[0-9]+)\. `)
	// sectionEnd matches what follows a list of criteria.
	sectionEnd = regexp.MustCompile(`^(#|\*\*[A-Z][^*]*\.\*\*)`)
	listItem   = regexp.MustCompile(`^(- |[0-9]+\. )`)
	criterion  = regexp.MustCompile(`^[A-Z]+-[0-9]+/[0-9]+$`)
)

const acceptancePrefix = "**Acceptance.**"

// readCriteria returns every criterion of the documents, in their order. A
// requirement's Acceptance is either a list, one criterion to an item, or a
// paragraph, which is one criterion.
func readCriteria(tree string) ([]string, error) {
	documents, err := filepath.Glob(filepath.Join(tree, "docs", "*.md"))
	if err != nil {
		return nil, errors.Wrap(err, "listing the documents")
	}
	var criteria []string
	var id string
	accepted := map[string]bool{}
	items := 0
	in, fenced := false, false
	// end adds the criteria of the Acceptance section that was being read.
	end := func() {
		if in {
			for i := range max(items, 1) {
				criteria = append(criteria, fmt.Sprintf("%s/%d", id, i+1))
			}
		}
		in, items = false, 0
	}
	for _, document := range documents {
		content, err := os.ReadFile(document)
		if err != nil {
			return nil, errors.Wrap(err, "reading a document")
		}
		for line := range strings.Lines(string(content)) {
			if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
				fenced = !fenced
				continue
			}
			if fenced {
				continue
			}
			switch m := heading.FindStringSubmatch(line); {
			case m != nil:
				end()
				id = m[1]
				if _, ok := accepted[id]; ok {
					return nil, errors.New(id + " is defined twice")
				}
				accepted[id] = false
			case strings.HasPrefix(line, acceptancePrefix) && id != "":
				in = true
				accepted[id] = true
			case sectionEnd.MatchString(line):
				end()
			case in && listItem.MatchString(line):
				items++
			}
		}
		end()
		id = ""
	}
	var without []string
	for name, ok := range accepted {
		if !ok {
			without = append(without, name)
		}
	}
	if len(without) > 0 {
		slices.Sort(without)
		return nil, errors.New("no Acceptance section: " + strings.Join(without, ", "))
	}
	// A pattern that stopped matching would let every name pass (ENG-10).
	if len(criteria) == 0 {
		return nil, errors.New("no criteria found in docs")
	}
	return criteria, nil
}

// readOnly returns the criteria of a file that holds one at the start of each
// line.
func readOnly(path string, criteria []string) ([]string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.Wrap(err, "reading the file of ONLY")
	}
	var named, faults []string
	number := 0
	for line := range strings.Lines(string(content)) {
		number++
		fields := strings.Fields(line)
		switch {
		case len(fields) == 0:
		case !criterion.MatchString(fields[0]):
			faults = append(faults, fmt.Sprintf("%s:%d: %q is not a criterion", path, number, fields[0]))
		case !slices.Contains(criteria, fields[0]):
			faults = append(faults, fmt.Sprintf("%s:%d: %s is not in the documents", path, number, fields[0]))
		case !slices.Contains(named, fields[0]):
			named = append(named, fields[0])
		}
	}
	if len(faults) > 0 {
		return nil, errors.New(strings.Join(faults, "\n"))
	}
	if len(named) == 0 {
		return nil, errors.New(path + " names no criterion")
	}
	return named, nil
}
