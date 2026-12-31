// Command desktop owns the native window. No CLI or external server required.
package main

import (
	"log"
	"runtime"

	"simdeck/internal/core"
)

func init() { runtime.LockOSThread() }

func main() {
	if err := core.RunDesktop(showWindow, chooseFolder); err != nil {
		log.Fatal(err)
	}
}
