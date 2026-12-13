package main

import (
	"strings"
	"testing"
)

func checkKt(t *testing.T, files map[string]string) []finding {
	t.Helper()
	got, err := checkKotlin([]string{write(t, files)})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestUnwiredComposeEntryIsReported(t *testing.T) {
	got := checkKt(t, map[string]string{"MainActivity.kt": `
class MainActivity : ComponentActivity() {
    override fun onCreate(state: Bundle?) {
        setContent { App() }
    }
}
`})
	if !has(got, ruleUninitialized) || !has(got, ruleUnwrappedRoot) {
		t.Errorf("an uninstrumented entry point was not reported: %v", rules(got))
	}
}

func TestDesktopWindowIsAnEntryPoint(t *testing.T) {
	got := checkKt(t, map[string]string{"main.kt": `
fun main() = application {
    Window(onCloseRequest = ::exitApplication, title = "Demo") { App() }
}
`})
	if !has(got, ruleUninitialized) || !has(got, ruleUnwrappedRoot) {
		t.Errorf("an uninstrumented desktop window was not reported: %v", rules(got))
	}
	if got := checkKt(t, map[string]string{"stats.kt": "val w = Window(size = 10)\n"}); len(got) != 0 {
		t.Errorf("something that is merely called Window was reported: %v", got)
	}
}

func TestDialogWindowNeedsItsOwnCapture(t *testing.T) {
	bare := checkKt(t, map[string]string{"a.kt": "DialogWindow(onCloseRequest = close) { Settings() }\n"})
	if !has(bare, ruleUnwrappedRoot) {
		t.Errorf("a bare DialogWindow was not reported: %v", rules(bare))
	}
	wrapped := checkKt(t, map[string]string{"a.kt": "DialogWindow(onCloseRequest = close) { TrailRoot { Settings() } }\n"})
	if len(wrapped) != 0 {
		t.Errorf("a wrapped DialogWindow was reported: %v", wrapped)
	}
}

// The normal multiplatform layout: entry point here, wiring over there.
func TestWiringInAnotherRootCounts(t *testing.T) {
	app := write(t, map[string]string{"MainActivity.kt": "fun main() { setContent { App() } }\n"})
	shared := write(t, map[string]string{"App.kt": `
fun start() = Trail.init { endpoint = "https://x/events" }
@Composable fun App() { TrailRoot { Screen() } }
`})
	got, err := checkKotlin([]string{app, shared})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("a wired app was reported: %v", got)
	}
}

func TestKotlinLibraryIsNotNagged(t *testing.T) {
	if got := checkKt(t, map[string]string{"Add.kt": "fun add(a: Int, b: Int) = a + b\n"}); len(got) != 0 {
		t.Errorf("a library with no entry point was reported: %v", got)
	}
}

func TestKotlinRules(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{"icon described as null", `IconButton(onClick = go) {
    Icon(Icons.Default.Refresh, contentDescription = null)
}`, ruleAnonymousControl},
		{"icon described as null, positional", `IconButton(onClick = { go() }) { Icon(Icons.Default.Refresh, null) }`, ruleAnonymousControl},
		{"painter icon, positional null", `IconButton(onClick = go) { Icon(painterResource(R.drawable.x), null) }`, ruleAnonymousControl},
		{"described icon", `IconButton(onClick = go) { Icon(Icons.Default.Refresh, contentDescription = "Refresh") }`, ""},
		{"described icon, positional", `IconButton(onClick = go) { Icon(Icons.Default.Refresh, "Refresh") }`, ""},
		{"named with Modifier.trail", `IconButton(onClick = go, modifier = Modifier.trail("refresh")) { Icon(Icons.Default.Refresh, null) }`, ""},
		{"icon next to text", `FloatingActionButton(onClick = go) { Icon(Icons.Add, null); Text("Add") }`, ""},
		{"a component of the app's own", `IconButton(onClick = go) { RefreshIcon() }`, ""},

		{"dialog", `Dialog(onDismissRequest = close) { Body() }`, ruleUnwrappedRoot},
		{"captured dialog", `Dialog(onDismissRequest = close) { Box(Modifier.trailCapture()) { Body() } }`, ""},
		{"captured alert", `AlertDialog(onDismissRequest = close, modifier = Modifier.trailCapture(), confirmButton = {})`, ""},
		{"a dialog being declared", `@Composable fun AlertDialog(text: String) { Body(text) }`, ""},

		{"bare ktor client", `val c = HttpClient(OkHttp) { install(Logging) }`, ruleRawTransport},
		{"empty ktor client", `val c = HttpClient()`, ruleRawTransport},
		{"correlated ktor client", `val c = HttpClient(OkHttp) {
    install(Logging)
    install(TrailHttp)
}`, ""},
		{"okhttp", `val c = OkHttpClient.Builder().build()`, ruleRawTransport},
		{"okhttp correlated by hand", `val c = OkHttpClient.Builder().addInterceptor { it.proceed(it.request().newBuilder().header("traceparent", Trail.currentTraceparent()).build()) }.build()`, ""},
		{"url connection", `val c = URL(u).openConnection()`, ruleRawTransport},
		{"url session", `NSURLSession.sharedSession.dataTaskWithRequest(request) { _, _, _ -> }.resume()`, ruleRawTransport},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := checkKt(t, map[string]string{"X.kt": c.src + "\n"})
			switch {
			case c.want == "" && len(got) != 0:
				t.Errorf("reported: %v", got)
			case c.want != "" && (len(got) != 1 || got[0].Rule != c.want):
				t.Errorf("got %v, want one %s", rules(got), c.want)
			}
		})
	}
}

func TestKotlinCommentsStringsAndTestsAreNotChecked(t *testing.T) {
	got := checkKt(t, map[string]string{
		"A.kt": `
// HttpClient()
/* outer /* OkHttpClient() */ HttpClient() */
val a = "HttpClient() ${ if (x) "Dialog(" else "}" } \" HttpClient()"
val b = """ "HttpClient()" """
val c = '"'
`,
		"src/commonTest/kotlin/T.kt":  "val c = HttpClient()\n",
		"src/androidTest/kotlin/U.kt": "val c = HttpClient()\n",
		"build/generated/G.kt":        "val c = HttpClient()\n",
	})
	if len(got) != 0 {
		t.Errorf("reported something that is not live code: %v", got)
	}
}

func TestKotlinFindingsPointAtTheRightLine(t *testing.T) {
	got := checkKt(t, map[string]string{"A.kt": "/* a\n b */\nval s = \"\"\"\n\n\"\"\"\nval c = HttpClient()\n"})
	if len(got) != 1 || got[0].Line != 6 {
		t.Errorf("got %v, want one finding on line 6", got)
	}
}

// Half-typed code must not hang or crash a build.
func TestUnfinishedKotlinDoesNotPanic(t *testing.T) {
	src := `Dialog(a = { "${ x( } """ ' /* IconButton(`
	for i := range len(src) {
		blanked := blankKotlin(src[:i])
		if len(blanked) != i {
			t.Fatalf("blanking %q changed its length", src[:i])
		}
		calls(blanked, reKtOverlay)
	}
	calls(blankKotlin(strings.Repeat("Dialog(", 50)), reKtOverlay)
}
