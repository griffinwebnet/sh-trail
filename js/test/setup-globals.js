// Installs the fake DOM as a side effect, and does nothing else.
//
// index.js reads document and location while it initialises, so the globals
// have to exist before it is evaluated. This used to be a top-level `await
// import(...)` in the test file, which worked but is the kind of thing that
// makes tooling squint at you.
//
// ESM evaluates imports depth-first in source order, so listing this above the
// module under test is enough. Plain static imports, no await, no dynamic
// import, no ceremony:
//
//	import './setup-globals.js'
//	import * as trail from '../index.js'
//
// Import order is load-bearing here. Prettier and friends leave it alone, but
// anything that sorts imports alphabetically would break it, which is worth
// knowing before somebody adds one.
import { installDOM } from './dom-stub.js'

installDOM()
