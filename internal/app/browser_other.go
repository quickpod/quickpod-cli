//go:build !(js && wasm)

package app

// BrowserBuild is true in the console build (GOOS=js GOARCH=wasm), which runs
// inside console.quickpod.io with the session of the signed-in account.
const BrowserBuild = false
