// Command shtrail-check fails a build when instrumentation coverage has holes.
//
// The problem it solves: a trail that depends on someone remembering to
// instrument each new route or control degrades silently. Nobody notices until
// they need the trail and it is not there, usually months later, during an
// incident. Wrapping the router and delegating interaction capture removes
// most of that risk; this closes the rest by making coverage a build-time
// guarantee rather than a discipline.
//
//	shtrail-check --go ./api --js ./app/src --js ./packages/shared/src
//	shtrail-check --go ./api --kotlin ./composeApp/src
//
// Exits non-zero on any finding. Exemptions live in .shtrailignore and each
// requires a reason.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Rule identifiers, stable so .shtrailignore entries keep working.
const (
	ruleUninitialized    = "UNINITIALIZED"
	ruleUnwrappedRoute   = "UNWRAPPED_ROUTE"
	ruleUnwrappedRoot    = "UNWRAPPED_ROOT"
	ruleAnonymousControl = "ANONYMOUS_CONTROL"
	ruleRawTransport     = "RAW_TRANSPORT"
)

type finding struct {
	File   string
	Line   int
	Rule   string
	Detail string
}

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

func main() {
	var goRoots, jsRoots, ktRoots stringList
	flag.Var(&goRoots, "go", "directory of Go sources to check (repeatable)")
	flag.Var(&jsRoots, "js", "directory of JS/JSX/TS/TSX sources to check (repeatable)")
	flag.Var(&ktRoots, "kotlin", "directory of Kotlin/Compose sources to check (repeatable)")
	ignorePath := flag.String("ignore", ".shtrailignore", "path to the allowlist file")
	quiet := flag.Bool("quiet", false, "print findings only, no summary")
	flag.Parse()

	if len(goRoots) == 0 && len(jsRoots) == 0 && len(ktRoots) == 0 {
		fatal("nothing to check; pass --go, --js and/or --kotlin")
	}

	allow, allowErrs, err := loadAllowlist(*ignorePath)
	if err != nil {
		fatal("%v", err)
	}

	var findings []finding
	findings = append(findings, allowErrs...)

	for _, root := range goRoots {
		f, err := checkGo(root)
		if err != nil {
			fatal("%s: %v", root, err)
		}
		findings = append(findings, f...)
	}
	for _, root := range jsRoots {
		f, err := checkJS(root)
		if err != nil {
			fatal("%s: %v", root, err)
		}
		findings = append(findings, f...)
	}
	ktFindings, err := checkKotlin(ktRoots)
	if err != nil {
		fatal("%v", err)
	}
	findings = append(findings, ktFindings...)

	kept, allowed := allow.partition(findings)
	sort.Slice(kept, func(i, j int) bool {
		if kept[i].File != kept[j].File {
			return kept[i].File < kept[j].File
		}
		return kept[i].Line < kept[j].Line
	})

	for _, f := range kept {
		fmt.Printf("\n  %s:%d\n    %s  [%s]\n", f.File, f.Line, f.Detail, f.Rule)
	}

	if !*quiet {
		fmt.Printf("\n%d finding(s), %d allowlisted\n", len(kept), allowed)
	}
	if len(kept) > 0 {
		os.Exit(1)
	}
}

// fatal reports a problem the user has to fix and stops with the
// distinguishable exit code 2, 1 means "findings", which is a different
// outcome and CI should be able to tell them apart.
//
// The write to stderr is deliberately unchecked: it can fail on a closed pipe,
// there is nothing useful to do about that, and the exit code still carries
// the result.
func fatal(format string, args ...any) {
	_, _ = fmt.Fprintf(os.Stderr, "shtrail-check: "+format+"\n", args...)
	os.Exit(2)
}

// walk visits every file under root whose extension matches, skipping the
// directories that never contain hand-written source.
func walk(root string, exts map[string]bool, fn func(path string) error) error {
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", "dist", "build", "vendor", ".git", ".gradle", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !exts[strings.ToLower(filepath.Ext(path))] {
			return nil
		}
		return fn(path)
	})
}
