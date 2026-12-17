// openconnect-gui-helper is the only program the sudoers rule allows. It runs
// as root, so it trusts nothing from the caller: see package helper.
package main

import (
	"fmt"
	"os"

	"github.com/Battosuai/go-openconnect-gui/internal/helper"
)

func main() {
	if len(os.Args) < 2 {
		fail("usage: openconnect-gui-helper --version | connect … | disconnect")
	}
	var err error
	switch os.Args[1] {
	case "--version":
		oc := helper.Openconnect()
		if oc == "" {
			oc = "openconnect not found"
		}
		fmt.Printf("%s (%s)\n", helper.Version, oc)
		return
	case "connect":
		var a helper.ConnectArgs
		if a, err = helper.ParseConnect(os.Args[2:]); err == nil {
			err = helper.Connect(a) // only returns on failure
		}
	case "disconnect":
		err = helper.Disconnect()
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fail(err.Error())
	}
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "openconnect-gui-helper:", msg)
	os.Exit(2)
}
