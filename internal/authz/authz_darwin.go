//go:build cgo

package authz

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <stdlib.h>
#include "authz_darwin.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"unsafe"
)

// Supported reports whether this build can show the macOS dialog.
const Supported = true

// New makes an empty authorization reference for the daemon to ask on, and
// returns its external form. Call free once the daemon has answered.
func New() (form []byte, free func(), err error) {
	var ref C.AuthorizationRef
	var ext C.AuthorizationExternalForm
	if st := C.llmnet_authz_new(&ref, &ext); st != C.errAuthorizationSuccess {
		return nil, nil, fmt.Errorf("create authorization reference: status %d", int(st))
	}
	return C.GoBytes(unsafe.Pointer(&ext), C.int(unsafe.Sizeof(ext))), func() { C.llmnet_authz_free(ref) }, nil
}

// Ask has macOS authenticate the person who owns form's session, showing
// prompt. It blocks until they answer, and returns nil only if they did.
func Ask(form []byte, prompt string) error {
	if err := CheckRight(); err != nil {
		return err
	}
	var ext C.AuthorizationExternalForm
	if len(form) != FormSize || len(form) != int(unsafe.Sizeof(ext)) {
		return errors.New("authorization reference has the wrong size")
	}
	copy(unsafe.Slice((*byte)(unsafe.Pointer(&ext)), len(form)), form)
	var ref C.AuthorizationRef
	if st := C.llmnet_authz_import(&ext, &ref); st != C.errAuthorizationSuccess {
		return fmt.Errorf("authorization reference refused: status %d", int(st))
	}
	defer C.llmnet_authz_free(ref)

	right, text := C.CString(Right), C.CString(prompt)
	defer C.free(unsafe.Pointer(right))
	defer C.free(unsafe.Pointer(text))
	switch st := C.llmnet_authz_copy(ref, right, text); st {
	case C.errAuthorizationSuccess:
		return nil
	case C.errAuthorizationCanceled, C.errAuthorizationDenied:
		return ErrRefused
	case C.errAuthorizationInteractionNotAllowed:
		return ErrNoDialog
	default:
		return fmt.Errorf("%w (status %d)", ErrRefused, int(st))
	}
}

// CheckRight reports whether Right is defined exactly as RightPlist says.
func CheckRight() error { return checkRight(Right) }

func checkRight(right string) error {
	name := C.CString(right)
	defer C.free(unsafe.Pointer(name))
	var why [256]C.char
	if C.llmnet_authz_check_right(name, &why[0], C.int(len(why))) != 0 {
		return fmt.Errorf("the %s authorization right can't be trusted: %s; run `llmnet setup --system` again", right, C.GoString(&why[0]))
	}
	return nil
}
