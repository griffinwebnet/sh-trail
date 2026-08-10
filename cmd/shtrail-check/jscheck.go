package main

import (
	"bufio"
	"os"
	"regexp"
	"strings"
)

// Regexes. Parsing JSX. I'm aware.
//
// A real parser is a dependency, and this package doesn't take dependencies.
// For the three things we care about (a React root, a control, a transport
// that dodges the wrapper) patterns get it right often enough to be worth
// having. They'll be wrong sometimes. That's what .shtrailignore is for.
//
// The Go half uses go/ast and is exact. That's the one that gets to be strict.
var (
	reCreateRoot = regexp.MustCompile(`createRoot\s*\(`)
	reTrailRoot  = regexp.MustCompile(`TrailBoundary|useRouteLogging|trail\.init|from ['"]sh-trail`)
	// Deliberately NOT a check on plain `fetch(`. sh-trail wraps the global,
	// so every call to it is already correlated, flagging them was wrong, and
	// the first real run against an application proved it by reporting a call
	// that was working exactly as intended.
	//
	// What genuinely escapes the wrapper is a different transport, or a
	// reference to fetch captured before init replaced it.
	reRawTransport = regexp.MustCompile(`new\s+XMLHttpRequest|navigator\.sendBeacon|\bfetch\.bind\s*\(`)
	reTransportOK  = regexp.MustCompile(`sh-trail|realFetch`)

	// Opening tags of elements a user interacts with.
	reControl = regexp.MustCompile(`<(button|a|select|textarea|summary)\b`)
	reInput   = regexp.MustCompile(`<input\b`)

	// Anything that gives the control a name in the trail.
	reIdentified = regexp.MustCompile(`\b(id|data-trail|aria-label|name|title|logLabel)\s*=`)
	// A component rather than a raw element; identity comes from its own file.
	reComponentAttr = regexp.MustCompile(`\{\s*\.\.\.`)
)

var jsExts = map[string]bool{".js": true, ".jsx": true, ".ts": true, ".tsx": true, ".mjs": true}

func checkJS(root string) ([]finding, error) {
	var out []finding

	err := walk(root, jsExts, func(path string) error {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		// Read-only: a failed close cannot lose data, but discarding the error
		// silently is what the linter is right to object to.
		defer func() { _ = f.Close() }()

		var (
			lines     []string
			hasRoot   bool
			hasTrail  bool
			rootLine  int
			inComment bool
		)

		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			lines = append(lines, scanner.Text())
		}
		if err := scanner.Err(); err != nil {
			return err
		}

		for i, raw := range lines {
			var line string
			line, inComment = strip(raw, inComment)
			if strings.TrimSpace(line) == "" {
				continue
			}
			n := i + 1

			if reCreateRoot.MatchString(line) {
				hasRoot = true
				rootLine = n
			}
			if reTrailRoot.MatchString(line) {
				hasTrail = true
			}

			if reRawTransport.MatchString(line) && !reTransportOK.MatchString(line) {
				out = append(out, finding{
					File: path, Line: n, Rule: ruleRawTransport,
					Detail: "request made outside the wrapped fetch, XMLHttpRequest and sendBeacon are invisible to the instrumentation, so this call will not appear in the trail",
				})
			}

			if control := controlAt(line); control != "" {
				out = append(out, finding{
					File: path, Line: n, Rule: ruleAnonymousControl,
					Detail: "<" + control + "> has no id, data-trail, aria-label or static text, it will be recorded as an unidentifiable control",
				})
			}
		}

		if hasRoot && !hasTrail {
			out = append(out, finding{
				File: path, Line: rootLine, Rule: ruleUnwrappedRoot,
				Detail: "createRoot() with no sh-trail wiring, client-side navigation and render errors will not be recorded",
			})
		}
		return nil
	})
	return out, err
}

// controlAt returns the tag name when a line opens an interactive element with
// no way to identify it, or "" otherwise.
func controlAt(line string) string {
	var tag string
	var at []int
	switch {
	case reControl.MatchString(line):
		at = reControl.FindStringIndex(line)
		tag = strings.Trim(line[at[0]:at[1]], "<")
	case reInput.MatchString(line):
		at = reInput.FindStringIndex(line)
		tag = "input"
	default:
		return ""
	}

	if reIdentified.MatchString(line) || reComponentAttr.MatchString(line) {
		return ""
	}
	// Static text is a perfectly good label.
	if hasStaticText(line, at[0]) {
		return ""
	}
	return tag
}

// hasStaticText: is there readable text after the opening tag, which the
// listener would happily use as a label.
//
// Note the scan starts at the tag and not at the start of the line. Arrow
// functions contain a '>' as well, so the first version of this cheerfully
// reported every single `() => <button>Sign in</button>` in the codebase as
// unlabelled. Caught by its own test, thankfully, and not by me.
func hasStaticText(line string, tagStart int) bool {
	rest := line[tagStart:]
	open := strings.Index(rest, ">")
	if open < 0 {
		// The tag continues onto the next line; assume a label rather than
		// generate noise. Under-reporting beats crying wolf.
		return true
	}
	// A self-closing tag has no children, so there is no text to find.
	if open > 0 && rest[open-1] == '/' {
		return false
	}

	rest = rest[open+1:]
	before, _, closed := strings.Cut(rest, "<")
	if !closed {
		return strings.TrimSpace(rest) != ""
	}
	text := strings.TrimSpace(before)
	// A JSX expression is not static text, its value is unknowable here.
	if strings.HasPrefix(text, "{") {
		return false
	}
	return text != ""
}

// strip pulls comments out so their contents don't set off a match. It's crude
// and it doesn't handle string literals at all yet.
//
// FIXME: a template literal containing `<button` will still trip this. Hasn't
// come up but I'm sure it will tick me off enough to address this eventually.
func strip(line string, inComment bool) (string, bool) {
	if inComment {
		if i := strings.Index(line, "*/"); i >= 0 {
			return strip(line[i+2:], false)
		}
		return "", true
	}
	if i := strings.Index(line, "//"); i >= 0 {
		line = line[:i]
	}
	if i := strings.Index(line, "/*"); i >= 0 {
		head := line[:i]
		if j := strings.Index(line[i:], "*/"); j >= 0 {
			return strip(head+line[i+j+2:], false)
		}
		return head, true
	}
	return line, false
}
