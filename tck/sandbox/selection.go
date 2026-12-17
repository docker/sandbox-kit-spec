package sandbox

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// selects reports whether a selection entry names a requirement: the id
// itself, or a prefix ending where a "/" begins, so "ssh-agent@1" reaches
// every check on that page while "SPEC-v3 §7" does not reach
// "SPEC-v3 §7.1.1/conflicts".
func selects(entry, requirement string) bool {
	return requirement == entry || strings.HasPrefix(requirement, entry+"/")
}

func anySelects(entries []string, requirement string) bool {
	return slices.ContainsFunc(entries, func(entry string) bool { return selects(entry, requirement) })
}

// checkSelection names every Only and Skip entry that matches none of the
// checks. A run refuses them before it reaches the adapter: an entry that
// selects nothing is a typo or an id renamed since the caller wrote it,
// and running anyway would report a filter that was never applied.
func (e *Env) checkSelection(checks []check) error {
	var errs []error
	for _, list := range []struct {
		flag    string
		entries []string
	}{{"--only", e.Only}, {"--skip", e.Skip}} {
		for _, entry := range list.entries {
			if !slices.ContainsFunc(checks, func(c check) bool { return selects(entry, c.requirement) }) {
				errs = append(errs, fmt.Errorf("%s entry %q matches no requirement", list.flag, entry))
			}
		}
	}
	return errors.Join(errs...)
}

// deselectedBy names the flag that leaves a check out, or "" when it runs.
// --only is named first when both apply: the check was out without --skip.
func (e *Env) deselectedBy(requirement string) string {
	if len(e.Only) > 0 && !anySelects(e.Only, requirement) {
		return "--only"
	}
	if anySelects(e.Skip, requirement) {
		return "--skip"
	}
	return ""
}
