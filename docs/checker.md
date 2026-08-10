# Coverage checking

```sh
go run github.com/griffinwebnet/sh-trail/cmd/shtrail-check \
  --go ./api --js ./web/src --js ./packages/shared/src
```

Exits 1 on any finding.

## Why it exists

Wrapping the router and delegating interaction capture removes most of the risk
that instrumentation rots, new routes and new buttons are covered without
anybody doing anything. This closes the rest.

The failure mode it prevents is specific: someone adds a second `http.Server`,
or a new entry point, or an icon-only button with nothing to name it, and the
trail silently has a hole. Nobody notices until an incident, months later, when
the trail is the thing you reach for.

A warning nobody reads does not prevent that. This fails the build.

## Rules

| Rule | What it catches |
| --- | --- |
| `UNINITIALIZED` | a tree containing an HTTP server but no `trail.Init`, records have nowhere to go |
| `UNWRAPPED_ROUTE` | an `http.Server{Handler:}` or `ListenAndServe` whose handler does not derive from `httpmw.Wrap` |
| `UNWRAPPED_ROOT` | `createRoot()` in a file with no sh-trail wiring |
| `ANONYMOUS_CONTROL` | an interactive element with no `data-trail`, `id`, `aria-label`, `name` or static text |
| `RAW_TRANSPORT` | `XMLHttpRequest` or `sendBeacon`, the fetch wrapper cannot see these |

Wrapping through a variable, or nested inside other middleware, counts:

```go
h := httpmw.Wrap(mux)
srv := &http.Server{Handler: cors(h)}     // clean
```

A plain `fetch()` is **not** reported. sh-trail wraps the global, so every call
is already correlated. (The rule originally flagged them; the first run against
a real application reported a call that was working exactly as intended, which
is why it no longer does.)

## Accuracy

The Go analysis is AST-based and exact for the shapes it recognises, a
composite literal and the two `ListenAndServe` functions are the only ways
`net/http` gets a root handler.

The JS analysis is pattern-based. A real JSX parser is a dependency this
package will not take, and for these shapes patterns are good enough to be
useful. They will occasionally be wrong, which is what the allowlist is for.
Test files, `node_modules`, `dist`, `build` and `vendor` are skipped.

## .shtrailignore

```
# path-prefix          RULE                reason
app/src/pages/Map.jsx  ANONYMOUS_CONTROL   canvas overlay, nothing to name
api/internal/probe     UNWRAPPED_ROUTE     liveness listener, deliberately silent
```

**Every entry needs a reason.** An exemption without one is itself reported —
"we allowlisted this" with no explanation is how a deliberate decision decays
into an unexamined default nobody dares remove.

Paths match either as a prefix or mid-path, and separators are normalised, so
an allowlist written on Windows works on a Linux build server and does not
depend on which directory CI happens to run from.

## CI

```yaml
- name: Trail coverage
  run: |
    go run github.com/griffinwebnet/sh-trail/cmd/shtrail-check \
      --go ./api --js ./web/src
```

Run it alongside `go vet` and the linter. It is fast, it parses, it does not
build.
