//go:build !windows

package main

func openBrowser(url string) {
	// Headless/non-Windows servers do not auto-open a browser.
}
