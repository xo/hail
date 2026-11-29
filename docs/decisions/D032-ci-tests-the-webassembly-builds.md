# D32. CI tests the WebAssembly builds

Status: Decided. Amends D17.

W16 proposed on 2026-11-29 that CI build and test the WebAssembly builds,
where D17 says that a person tests them by hand. The maintainer accepted
this on the same day.

The job `wasm` of `.github/workflows/test.yml` builds hail for `wasip1` and
`js` with Go and with TinyGo. It runs the WASI tests under wazero, and the
test of the page in `test/` under the Chrome of the runner (D31). The
maintainer asked on 2026-11-29 for the test with chromedp, and the job runs
it so that a change that breaks the page fails at once. The job takes a few
minutes, because each test builds hail twice.
