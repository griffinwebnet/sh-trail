package main

import (
	"os"
	"path/filepath"
	"testing"
)

// write lays out a fixture tree in a temp dir. Fixtures are written at test
// time rather than committed, so the Go toolchain never tries to build them.
func write(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func rules(findings []finding) []string {
	out := make([]string, 0, len(findings))
	for _, f := range findings {
		out = append(out, f.Rule)
	}
	return out
}

func has(findings []finding, rule string) bool {
	for _, f := range findings {
		if f.Rule == rule {
			return true
		}
	}
	return false
}

func TestUnwrappedServerIsReported(t *testing.T) {
	dir := write(t, map[string]string{"main.go": `
package main

import "net/http"

func main() {
	mux := http.NewServeMux()
	srv := &http.Server{Handler: mux}
	_ = srv
}
`})

	got, err := checkGo(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !has(got, ruleUnwrappedRoute) {
		t.Errorf("an unwrapped http.Server was not reported: %v", rules(got))
	}
}

func TestWrappedServerIsClean(t *testing.T) {
	dir := write(t, map[string]string{"main.go": `
package main

import (
	"net/http"

	"github.com/griffinwebnet/sh-trail/httpmw"
	"github.com/griffinwebnet/sh-trail/trail"
)

func main() {
	_, _ = trail.Init(trail.Options{})
	mux := http.NewServeMux()
	srv := &http.Server{Handler: httpmw.Wrap(mux)}
	_ = srv
}
`})

	got, err := checkGo(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("a correctly wrapped server was reported: %v", got)
	}
}

// Wrapping through a variable, or under other middleware, still counts —
// otherwise the rule would push people into one rigid call shape.
func TestWrappedThroughVariableOrNestedMiddlewareIsClean(t *testing.T) {
	cases := map[string]string{
		"via variable": `
	h := httpmw.Wrap(mux)
	srv := &http.Server{Handler: h}
	_ = srv`,
		"nested inside other middleware": `
	srv := &http.Server{Handler: cors(httpmw.Wrap(mux))}
	_ = srv`,
		"listen and serve": `
	_ = http.ListenAndServe(":8080", httpmw.Wrap(mux))`,
	}

	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			dir := write(t, map[string]string{"main.go": `
package main

import (
	"net/http"

	"github.com/griffinwebnet/sh-trail/httpmw"
	"github.com/griffinwebnet/sh-trail/trail"
)

func cors(h http.Handler) http.Handler { return h }

func main() {
	_, _ = trail.Init(trail.Options{})
	mux := http.NewServeMux()
` + body + `
}
`})
			got, err := checkGo(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 0 {
				t.Errorf("reported a wrapped server: %v", got)
			}
		})
	}
}

func TestMissingInitIsReportedOnlyWhenAServerExists(t *testing.T) {
	withServer := write(t, map[string]string{"main.go": `
package main

import (
	"net/http"

	"github.com/griffinwebnet/sh-trail/httpmw"
)

func main() {
	_ = http.ListenAndServe(":8080", httpmw.Wrap(http.NewServeMux()))
}
`})
	got, err := checkGo(withServer)
	if err != nil {
		t.Fatal(err)
	}
	if !has(got, ruleUninitialized) {
		t.Errorf("a server with no trail.Init was not reported: %v", rules(got))
	}

	// A library has no business calling Init, so it must not be nagged.
	libraryOnly := write(t, map[string]string{"lib.go": `
package lib

func Add(a, b int) int { return a + b }
`})
	got, err = checkGo(libraryOnly)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("a library with no server was reported: %v", got)
	}
}

func TestTestFilesAreNotChecked(t *testing.T) {
	dir := write(t, map[string]string{"main_test.go": `
package main

import "net/http"

func helper() { _ = &http.Server{Handler: http.NewServeMux()} }
`})
	got, err := checkGo(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("a test file was reported: %v", got)
	}
}

func TestUnwiredReactRootIsReported(t *testing.T) {
	dir := write(t, map[string]string{"main.jsx": `
import { createRoot } from 'react-dom/client'
createRoot(document.getElementById('root')).render(<App />)
`})
	got, err := checkJS(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !has(got, ruleUnwrappedRoot) {
		t.Errorf("a React root with no sh-trail wiring was not reported: %v", rules(got))
	}
}

func TestWiredReactRootIsClean(t *testing.T) {
	dir := write(t, map[string]string{"main.jsx": `
import { createRoot } from 'react-dom/client'
import { trail } from 'sh-trail'
trail.init({ endpoint: '/api/v1/events' })
createRoot(document.getElementById('root')).render(<App />)
`})
	got, err := checkJS(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("a wired root was reported: %v", got)
	}
}

func TestAnonymousControlIsReported(t *testing.T) {
	dir := write(t, map[string]string{"Page.jsx": `
export function Page() {
  return <button onClick={go} />
}
`})
	got, err := checkJS(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !has(got, ruleAnonymousControl) {
		t.Errorf("an unidentifiable control was not reported: %v", rules(got))
	}
}

// Anything that gives the control a readable name in the trail is enough.
func TestIdentifiedControlsAreClean(t *testing.T) {
	lines := map[string]string{
		"static text": `<button onClick={go}>Sign in</button>`,
		"id":          `<button id="btn-signin" onClick={go} />`,
		"data-trail":  `<button data-trail="signin" onClick={go} />`,
		"aria-label":  `<button aria-label="Sign in" onClick={go} />`,
		"name":        `<input name="email" />`,
		"spread prop": `<button {...props} />`,
	}
	for name, jsx := range lines {
		t.Run(name, func(t *testing.T) {
			dir := write(t, map[string]string{"Page.jsx": "export const P = () => " + jsx + "\n"})
			got, err := checkJS(dir)
			if err != nil {
				t.Fatal(err)
			}
			if has(got, ruleAnonymousControl) {
				t.Errorf("an identified control was reported: %v", got)
			}
		})
	}
}

// A plain fetch() is correlated by the wrapped global and must NOT be
// reported. Getting this wrong produced a false positive on the first real
// run against an application.
func TestPlainFetchIsNotReported(t *testing.T) {
	dir := write(t, map[string]string{"api.js": `
export async function apiFetch(path) {
  const res = await fetch(path, { method: 'GET' })
  return res.json()
}
`})
	got, err := checkJS(dir)
	if err != nil {
		t.Fatal(err)
	}
	if has(got, ruleRawTransport) {
		t.Errorf("a plain fetch() was reported, but the global wrapper covers it: %v", got)
	}
}

func TestTransportsTheWrapperCannotSeeAreReported(t *testing.T) {
	for name, body := range map[string]string{
		"xhr":    "const x = new XMLHttpRequest()\n",
		"beacon": "navigator.sendBeacon('/x', data)\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := write(t, map[string]string{"x.js": body})
			got, err := checkJS(dir)
			if err != nil {
				t.Fatal(err)
			}
			if !has(got, ruleRawTransport) {
				t.Errorf("%s was not reported: %v", name, rules(got))
			}
		})
	}
}

func TestCommentsDoNotTriggerFindings(t *testing.T) {
	dir := write(t, map[string]string{"x.js": `
// const x = new XMLHttpRequest()
/* <button /> */
export const ok = 1
`})
	got, err := checkJS(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("commented-out code was reported: %v", got)
	}
}

func TestAllowlistExemptsWithAReason(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".shtrailignore")
	body := "" +
		"# canvas overlay has no meaningful label\n" +
		"app/src/pages/Map.jsx  ANONYMOUS_CONTROL  canvas overlay, nothing to name\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	allow, problems, err := loadAllowlist(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 0 {
		t.Fatalf("a well-formed allowlist reported problems: %v", problems)
	}

	kept, allowed := allow.partition([]finding{
		{File: "app/src/pages/Map.jsx", Line: 10, Rule: ruleAnonymousControl},
		{File: "app/src/pages/Sites.jsx", Line: 4, Rule: ruleAnonymousControl},
		{File: "app/src/pages/Map.jsx", Line: 11, Rule: ruleUnwrappedRoot},
	})
	if allowed != 1 {
		t.Errorf("allowed %d, want 1", allowed)
	}
	if len(kept) != 2 {
		t.Errorf("kept %d findings, want 2, the exemption is path- and rule-specific", len(kept))
	}
}

// An exemption nobody explained is how a deliberate decision decays into an
// unexamined default.
func TestAllowlistEntryWithoutAReasonIsItselfAFinding(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".shtrailignore")
	if err := os.WriteFile(path, []byte("app/src  ANONYMOUS_CONTROL\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, problems, err := loadAllowlist(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 1 || problems[0].Rule != "ALLOWLIST_NO_REASON" {
		t.Errorf("an unreasoned exemption was accepted: %v", problems)
	}
}

func TestMissingAllowlistIsFine(t *testing.T) {
	allow, problems, err := loadAllowlist(filepath.Join(t.TempDir(), "nope"))
	if err != nil {
		t.Fatalf("a missing allowlist should be the normal case: %v", err)
	}
	if allow == nil || len(problems) != 0 {
		t.Error("a missing allowlist produced problems")
	}
}

// Allowlists written on Windows must apply on the Linux build server.
func TestAllowlistPathsAreSeparatorInsensitive(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".shtrailignore")
	if err := os.WriteFile(path, []byte("app/src/pages  ANONYMOUS_CONTROL  reason\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	allow, _, err := loadAllowlist(path)
	if err != nil {
		t.Fatal(err)
	}

	kept, allowed := allow.partition([]finding{
		{File: `..\app\src\pages\Sites.jsx`, Rule: ruleAnonymousControl},
	})
	if allowed != 1 || len(kept) != 0 {
		t.Errorf("a backslash path did not match a forward-slash exemption: kept=%v", kept)
	}
}

func TestNodeModulesIsSkipped(t *testing.T) {
	dir := write(t, map[string]string{
		"node_modules/pkg/index.js": "const x = new XMLHttpRequest()\n",
		"src/ok.js":                 "export const ok = 1\n",
	})
	got, err := checkJS(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("a dependency was reported: %v", got)
	}
}

func TestNormalisePathHandlesBothSeparators(t *testing.T) {
	for in, want := range map[string]string{
		`.\app\src`:   "app/src",
		"./app/src":   "app/src",
		`app\src`:     "app/src",
		"app/src":     "app/src",
		`..\api\x.go`: "../api/x.go",
	} {
		if got := normalise(in); got != want {
			t.Errorf("normalise(%q) = %q, want %q", in, got, want)
		}
	}
}
