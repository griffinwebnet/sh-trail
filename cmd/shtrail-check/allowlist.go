package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// allowlist exempts specific findings.
//
// Every entry requires a reason. An exemption without one is itself reported,
// because "we allowlisted this" with no explanation is how a deliberate
// decision decays into an unexamined default that nobody dares remove.
//
// Format, one per line:
//
//	<path-prefix>  <RULE>  <reason>
//
//	app/src/pages/Map.jsx   ANONYMOUS_CONTROL  canvas overlay, no meaningful label
//	api/internal/probe      UNWRAPPED_ROUTE    liveness listener, deliberately silent
type allowlist struct {
	entries []allowEntry
}

type allowEntry struct {
	prefix string
	rule   string
}

func loadAllowlist(path string) (*allowlist, []finding, error) {
	a := &allowlist{}

	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return a, nil, nil // no allowlist is the normal case
		}
		return nil, nil, err
	}
	// Read-only, so a failed close cannot lose data, but it is still an error
	// that would otherwise be discarded silently.
	defer func() { _ = f.Close() }()

	var problems []finding
	scanner := bufio.NewScanner(f)
	line := 0
	for scanner.Scan() {
		line++
		text := strings.TrimSpace(scanner.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}

		parts := strings.Fields(text)
		if len(parts) < 2 {
			problems = append(problems, finding{
				File: path, Line: line, Rule: "ALLOWLIST_MALFORMED",
				Detail: fmt.Sprintf("expected '<path> <RULE> <reason>', got %q", text),
			})
			continue
		}
		if len(parts) == 2 {
			problems = append(problems, finding{
				File: path, Line: line, Rule: "ALLOWLIST_NO_REASON",
				Detail: fmt.Sprintf("exemption for %s %s has no reason, say why, or remove it", parts[0], parts[1]),
			})
			continue
		}
		a.entries = append(a.entries, allowEntry{
			prefix: normalise(parts[0]),
			rule:   parts[1],
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, nil, err
	}
	return a, problems, nil
}

// partition splits findings into those that stand and a count of those
// exempted.
func (a *allowlist) partition(all []finding) (kept []finding, allowed int) {
	for _, f := range all {
		if a.covers(f) {
			allowed++
			continue
		}
		kept = append(kept, f)
	}
	return kept, allowed
}

func (a *allowlist) covers(f finding) bool {
	path := normalise(f.File)
	for _, e := range a.entries {
		if e.rule != f.Rule {
			continue
		}
		// Also match mid-path, because the checker is normally invoked with
		// relative roots ("--js ../app/src") while an allowlist is written
		// repo-relative. Requiring the two to agree on how many "../" to
		// include would make the file depend on where CI happens to cd to.
		if strings.HasPrefix(path, e.prefix) || strings.Contains(path, "/"+e.prefix) {
			return true
		}
	}
	return false
}

// normalise makes comparisons work regardless of separator style, so an
// allowlist written on Windows still applies on the Linux build server.
func normalise(p string) string {
	return strings.TrimPrefix(strings.ReplaceAll(p, "\\", "/"), "./")
}
