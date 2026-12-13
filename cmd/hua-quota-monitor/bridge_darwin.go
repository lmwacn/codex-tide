//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework AppKit -framework QuartzCore
#include <stdlib.h>
#include "native.h"
*/
import "C"

import (
	"github.com/lmwacn/codex-tide/assets"
	"os/exec"
	"strings"
	"unsafe"
)

func runNative() {
	icon := C.CBytes(assets.MenubarIcon)
	defer C.free(icon)
	appIcon := C.CBytes(assets.AppIcon)
	defer C.free(appIcon)
	C.run_menu(icon, C.size_t(len(assets.MenubarIcon)), appIcon, C.size_t(len(assets.AppIcon)))
}

func updateNative(encoded string) {
	withCString(encoded, func(value *C.char) { C.update_menu(value) })
}
func showBalance() bool { return C.show_balance() != 0 }
func saveBalance(show bool) {
	if show {
		C.save_balance(1)
	} else {
		C.save_balance(0)
	}
}
func chooseAuthFile() string { return takeCString(C.choose_auth_file()) }
func showAuthorizationURL(address string) {
	withCString(address, func(text *C.char) { C.show_authorization_url(text) })
}
func showFile(path string)     { withCString(path, func(text *C.char) { C.show_file(text) }) }
func quitNative()              { C.quit_menu() }
func openURL(url string) error { return exec.Command("/usr/bin/open", url).Run() }

//export quotaMenuAction
func quotaMenuAction(value *C.char) { handleMenuAction(C.GoString(value)) }

func withCString(value string, call func(*C.char)) {
	text := C.CString(value)
	defer C.free(unsafe.Pointer(text))
	call(text)
}

func takeCString(text *C.char) string {
	if text == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(text))
	return C.GoString(text)
}

func displayMessage(title, detail string) {
	withCString(title, func(t *C.char) {
		withCString(detail, func(d *C.char) { C.show_message(t, d) })
	})
}

func confirm(title, detail string) bool {
	var ok bool
	withCString(title, func(t *C.char) {
		withCString(detail, func(d *C.char) { ok = C.confirm_action(t, d) != 0 })
	})
	return ok
}

func ask(title, initial string) string {
	var answer string
	withCString(title, func(t *C.char) {
		withCString(initial, func(d *C.char) { answer = takeCString(C.read_text(t, d)) })
	})
	return strings.TrimSpace(answer)
}

func notifyReset(title, detail string) {
	withCString(title, func(t *C.char) {
		withCString(detail, func(d *C.char) { C.tide_notify(t, d) })
	})
}

func acquireInstance() (bool, error) { return true, nil }
func nativeAction(value string) bool { return false }
