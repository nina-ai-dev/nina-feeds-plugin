//go:build !wasip1

// nina-feeds-plugin is a WASM module only (main.go): GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared ./cmd/nina-feeds.
package main

func main() {
	println("nina-feeds-plugin is a WASM module for Nina: GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared")
}
