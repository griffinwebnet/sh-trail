package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Patterns again, for the same reason as the JS half: a Kotlin parser is a
// dependency. This one does blank out comments and strings properly first, and
// looks at a whole call rather than a line, because Compose calls are rarely on
// one line and the argument that matters is usually near the bottom.
var (
	// Where a Compose app begins, per platform.
	reKtEntry = regexp.MustCompile(`\b(setContent|ComposeUIViewController|ComposeViewport|singleWindowApplication)\b\s*[({]`)
	// Desktop's entry point has a name plenty of other things have too, so it
	// also has to say what happens when it is closed.
	reKtWindow      = regexp.MustCompile(`\bWindow\s*\(`)
	reKtWindowClose = regexp.MustCompile(`\bonCloseRequest\b|\bexitApplication\b`)

	reKtInit = regexp.MustCompile(`\bTrail\s*\.\s*init\b`)
	// The Compose capture, in either of its forms.
	reKtCapture = regexp.MustCompile(`\bTrailRoot\b|\btrailCapture\b`)

	reKtCaptureModifier = regexp.MustCompile(`\btrailCapture\b`)

	// These open a window of their own, which the capture on the main one
	// cannot see into.
	reKtOverlay = regexp.MustCompile(`\b(Dialog|AlertDialog|BasicAlertDialog|ModalBottomSheet|Popup|DropdownMenu|ExposedDropdownMenu)\s*[({]`)

	// Also its own window, but with nowhere to put a modifier: the capture goes
	// on the content.
	reKtDialogWindow = regexp.MustCompile(`\bDialogWindow\s*[({]`)

	// Controls that normally hold an icon and nothing else.
	reKtIconControl = regexp.MustCompile(`\b(IconButton|FilledIconButton|FilledTonalIconButton|OutlinedIconButton|IconToggleButton|FloatingActionButton|SmallFloatingActionButton|LargeFloatingActionButton)\s*[({]`)
	reKtNamed       = regexp.MustCompile(`\.\s*trail\s*\(|\btestTag\b|\bText\s*\(`)
	// An icon explicitly described as nothing, named or positional.
	reKtNoDescription = regexp.MustCompile(`\bcontentDescription\s*=\s*null\b|\b(?:Icon|Image)\s*\([^,()]*(?:\([^()]*\))?[^,()]*,\s*null\b`)
	reKtDescription   = regexp.MustCompile(`\bcontentDescription\s*=\s*([^\s,)]+)`)

	reKtKtorClient   = regexp.MustCompile(`\bHttpClient\s*[({]`)
	reKtRawTransport = regexp.MustCompile(`\bOkHttpClient\s*(?:\.\s*Builder\s*)?\(|\.\s*openConnection\s*\(|\bHttpClient\s*\.\s*(?:newHttpClient|newBuilder)\s*\(|\.\s*(?:dataTask|uploadTask|downloadTask)With\w+\s*\(`)
	reKtHTTPPlugin   = regexp.MustCompile(`\bTrailHttp\b`)
	// Somebody correlating a transport by hand.
	reKtByHand = regexp.MustCompile(`\bcurrentTraceparent\b`)

	// A declaration of something with one of these names is not a use of it.
	reKtDeclaration = regexp.MustCompile(`\b(fun|class|object|interface)\s+(<[^>]*>\s*)?([\w.]+\.)?$`)
)

var ktExts = map[string]bool{".kt": true}

// checkKotlin takes every root at once. A multiplatform app has its entry
// points in one module and its wiring in another, so judging each root alone
// would report an app that is set up exactly as it should be.
func checkKotlin(roots []string) ([]finding, error) {
	var out, entries []finding
	var hasInit, hasCapture bool

	for _, root := range roots {
		err := walk(root, ktExts, func(path string) error {
			if rel, err := filepath.Rel(root, path); err == nil && isKotlinTest(rel) {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			src := blankKotlin(string(raw))
			report := func(at int, rule, detail string) {
				out = append(out, finding{File: path, Line: lineAt(src, at), Rule: rule, Detail: detail})
			}

			hasInit = hasInit || reKtInit.MatchString(src)
			hasCapture = hasCapture || reKtCapture.MatchString(src)

			for _, c := range calls(src, reKtEntry) {
				entries = append(entries, finding{File: path, Line: lineAt(src, c.start)})
			}

			for _, c := range calls(src, reKtWindow) {
				if reKtWindowClose.MatchString(c.text) {
					entries = append(entries, finding{File: path, Line: lineAt(src, c.start)})
				}
			}

			for _, c := range calls(src, reKtDialogWindow) {
				if !reKtCapture.MatchString(c.text) {
					report(c.start, ruleUnwrappedRoot, c.name+" opens its own window, which the capture on the main one cannot see, put TrailRoot around its content")
				}
			}

			for _, c := range calls(src, reKtOverlay) {
				if !reKtCaptureModifier.MatchString(c.text) {
					report(c.start, ruleUnwrappedRoot, c.name+" opens its own window, which the capture on the main one cannot see, give it Modifier.trailCapture()")
				}
			}

			for _, c := range calls(src, reKtIconControl) {
				if anonymousIcon(c.text) {
					report(c.start, ruleAnonymousControl, c.name+" has no Modifier.trail, contentDescription or text, it will be recorded as an unidentifiable control")
				}
			}

			for _, c := range calls(src, reKtKtorClient) {
				if !reKtHTTPPlugin.MatchString(c.text) {
					report(c.start, ruleRawTransport, "HttpClient without install(TrailHttp), its requests will not appear in the trail")
				}
			}
			if !reKtHTTPPlugin.MatchString(src) && !reKtByHand.MatchString(src) {
				for _, c := range calls(src, reKtRawTransport) {
					report(c.start, ruleRawTransport, "request made outside a Ktor client with TrailHttp, it will not appear in the trail")
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	for _, e := range entries {
		if !hasInit {
			e.Rule, e.Detail = ruleUninitialized, "Compose entry point but no Trail.init, nothing will be recorded"
			out = append(out, e)
		}
		if !hasCapture {
			e.Rule, e.Detail = ruleUnwrappedRoot, "Compose entry point with no TrailRoot or Modifier.trailCapture(), presses will not be recorded"
			out = append(out, e)
		}
	}
	return out, nil
}

// anonymousIcon reports whether an icon control gives the trail nothing to call
// it. Anything unrecognised gets the benefit of the doubt: the icon may well be
// a component of the app's own that names itself.
func anonymousIcon(call string) bool {
	if reKtNamed.MatchString(call) {
		return false
	}
	for _, m := range reKtDescription.FindAllStringSubmatch(call, -1) {
		if m[1] != "null" {
			return false
		}
	}
	return reKtNoDescription.MatchString(call)
}

type call struct {
	name  string
	start int
	text  string // the call with its arguments and any trailing lambda
}

// calls finds each use of re, whose match must end on the call's opening
// bracket.
func calls(src string, re *regexp.Regexp) []call {
	var out []call
	for _, m := range re.FindAllStringIndex(src, -1) {
		if reKtDeclaration.MatchString(src[max(0, m[0]-80):m[0]]) {
			continue
		}
		end := closing(src, m[1]-1)
		if src[m[1]-1] == '(' {
			// foo(...) { ... } is one call.
			rest := strings.TrimLeft(src[end:], " \t\r\n")
			if strings.HasPrefix(rest, "{") {
				end = closing(src, len(src)-len(rest))
			}
		}
		out = append(out, call{
			name:  strings.TrimRight(src[m[0]:m[1]-1], " \t\r\n"),
			start: m[0],
			text:  src[m[0]:end],
		})
	}
	return out
}

// closing returns the index just past the bracket matching the one at open, or
// the end of the source if there isn't one.
func closing(src string, open int) int {
	depth := 0
	for i := open; i < len(src); i++ {
		switch src[i] {
		case '(', '{', '[':
			depth++
		case ')', '}', ']':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(src)
}

func lineAt(src string, at int) int { return strings.Count(src[:at], "\n") + 1 }

// isKotlinTest recognises test source sets: src/test, src/androidTest,
// src/commonTest and so on.
func isKotlinTest(rel string) bool {
	for _, dir := range strings.Split(filepath.ToSlash(filepath.Dir(rel)), "/") {
		if dir == "test" || strings.HasSuffix(dir, "Test") {
			return true
		}
	}
	return false
}

// blankKotlin replaces the contents of comments and string literals with
// spaces, keeping every offset and newline where it was. Quotes stay, so a
// literal argument still looks like an argument. A ${} template is blanked with
// the string around it.
func blankKotlin(src string) string {
	out := []byte(src)
	blank := func(from, to int) {
		for i := from; i < to && i < len(out); i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}

	for i := 0; i < len(src); {
		rest := src[i:]
		switch {
		case strings.HasPrefix(rest, "//"):
			end := i + len(rest)
			if n := strings.IndexByte(rest, '\n'); n >= 0 {
				end = i + n
			}
			blank(i, end)
			i = end

		case strings.HasPrefix(rest, "/*"):
			// Kotlin block comments nest, unlike nearly everybody else's.
			depth, j := 1, i+2
			for j < len(src) && depth > 0 {
				switch {
				case strings.HasPrefix(src[j:], "/*"):
					depth++
					j += 2
				case strings.HasPrefix(src[j:], "*/"):
					depth--
					j += 2
				default:
					j++
				}
			}
			blank(i, j)
			i = j

		case rest[0] == '"':
			end := stringEnd(src, i)
			blank(i+1, end-1)
			i = end

		case rest[0] == '\'':
			j := i + 1
			for j < len(src) && src[j] != '\'' && src[j] != '\n' {
				if src[j] == '\\' {
					j++
				}
				j++
			}
			blank(i+1, j)
			i = j + 1

		default:
			i++
		}
	}
	return string(out)
}

// stringEnd returns the index just past the string literal starting at i.
func stringEnd(src string, i int) int {
	quote := `"`
	if strings.HasPrefix(src[i:], `"""`) {
		quote = `"""`
	}
	for j := i + len(quote); j < len(src); {
		switch {
		case strings.HasPrefix(src[j:], quote):
			j += len(quote)
			// A raw string may end in extra quotes, which belong to it.
			for len(quote) == 3 && j < len(src) && src[j] == '"' {
				j++
			}
			return j
		case len(quote) == 1 && src[j] == '\\':
			j += 2
		case len(quote) == 1 && src[j] == '\n':
			return j // unterminated; do not swallow the rest of the file
		case strings.HasPrefix(src[j:], "${"):
			j = templateEnd(src, j+1)
		default:
			j++
		}
	}
	return len(src)
}

// templateEnd returns the index just past the template whose brace is at open,
// stepping over any strings inside it.
func templateEnd(src string, open int) int {
	depth := 0
	for j := open; j < len(src); {
		switch src[j] {
		case '"':
			j = stringEnd(src, j)
			continue
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return j + 1
			}
		}
		j++
	}
	return len(src)
}
