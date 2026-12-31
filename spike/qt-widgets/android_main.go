//go:build android

package main

import "C" // required for the //export directive below

// AndroidMain is called by the Qt for Android bootstrapper (via the
// generated stub shared library), on the process' main thread.
// Creating QWidget/QApplication here keeps Qt's threading rules intact.
//
//export AndroidMain
func AndroidMain() {
	runApp()
}

func main() {
	// Must stay empty: the Android build is loaded as a c-shared library.
}
