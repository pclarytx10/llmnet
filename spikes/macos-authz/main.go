//go:build darwin

// Command macosauthz is a spike for design decision D2: can the llmnet daemon
// verify that the person at the Mac authenticated to approve an install?
//
// The requester (CLI or agent) creates an empty AuthorizationRef and sends its
// external form to the verifier (the daemon). The verifier itself asks the
// system for the right, so it gets the answer from authd and never has to
// believe anything the requester says.
package main

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <stdlib.h>
#include "authz.h"
*/
import "C"

import (
	"bufio"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"time"
	"unsafe"
)

const (
	defaultRight  = "org.llmnet.approve"
	defaultSocket = "/private/var/run/llmnet-authz-spike/run/daemon.sock"
)

type request struct {
	Form []byte `json:"form"` // AuthorizationExternalForm
}

type reply struct {
	Code     string `json:"code,omitempty"`
	Done     bool   `json:"done,omitempty"`
	Approved bool   `json:"approved,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

type options struct {
	socket, right                                 string
	noInteraction, skipCheck, preauthorize, forge bool
	repeat                                        int
}

func main() {
	log.SetFlags(log.Ltime)
	if len(os.Args) < 2 {
		log.Fatal("usage: macosauthz verifier|request|check-right [flags]")
	}
	var o options
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	fs.StringVar(&o.socket, "socket", defaultSocket, "verifier socket")
	fs.StringVar(&o.right, "right", defaultRight, "authorization right")
	fs.BoolVar(&o.noInteraction, "no-interaction", false, "verifier: never show a dialog")
	fs.BoolVar(&o.skipCheck, "skip-definition-check", false, "verifier: SPIKE ONLY, use any right")
	fs.BoolVar(&o.preauthorize, "preauthorize", false, "request: authenticate first, then hand over the ref")
	fs.BoolVar(&o.forge, "forge", false, "request: send random bytes instead of a ref")
	fs.IntVar(&o.repeat, "repeat", 1, "request: ask this many times with one ref")
	fs.Parse(os.Args[2:])

	var err error
	switch os.Args[1] {
	case "verifier":
		err = verifier(o)
	case "request":
		err = requester(o)
	case "check-right":
		if err = checkRight(o.right); err == nil {
			fmt.Printf("%s: definition is acceptable\n", o.right)
		}
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		log.Fatal(err)
	}
}

func checkRight(right string) error {
	name := C.CString(right)
	defer C.free(unsafe.Pointer(name))
	var why [256]C.char
	if C.authz_check_right(name, &why[0], C.int(len(why))) != 0 {
		return fmt.Errorf("refusing %s: %s", right, C.GoString(&why[0]))
	}
	return nil
}

func statusText(st C.OSStatus) string {
	names := map[C.OSStatus]string{
		C.errAuthorizationSuccess:               "success",
		C.errAuthorizationDenied:                "denied",
		C.errAuthorizationCanceled:              "canceled by the user",
		C.errAuthorizationInteractionNotAllowed: "interaction not allowed",
		C.errAuthorizationInvalidRef:            "invalid authorization ref",
		C.errAuthorizationInternal:              "internal error",
		C.errAuthorizationExternalizeNotAllowed: "externalize not allowed",
		C.errAuthorizationInternalizeNotAllowed: "internalize not allowed",
	}
	return fmt.Sprintf("%d (%s)", int(st), names[st])
}

func copyRight(ref C.AuthorizationRef, right, prompt string, interactive, pre bool) C.OSStatus {
	name := C.CString(right)
	defer C.free(unsafe.Pointer(name))
	var p *C.char
	if prompt != "" {
		p = C.CString(prompt)
		defer C.free(unsafe.Pointer(p))
	}
	flag := func(b bool) C.int {
		if b {
			return 1
		}
		return 0
	}
	return C.authz_copy(ref, name, p, flag(interactive), flag(pre))
}

// approve asks authd, on the requester's ref, whether the person authenticates.
// Anything but success is a refusal.
func approve(o options, form []byte, code string) (bool, string) {
	if !o.skipCheck {
		if err := checkRight(o.right); err != nil {
			return false, err.Error()
		}
	}
	var ext C.AuthorizationExternalForm
	if len(form) != int(unsafe.Sizeof(ext)) {
		return false, "external form has the wrong size"
	}
	copy(unsafe.Slice((*byte)(unsafe.Pointer(&ext)), len(form)), form)
	var ref C.AuthorizationRef
	if st := C.authz_import(&ext, &ref); st != C.errAuthorizationSuccess {
		return false, "import: " + statusText(st)
	}
	defer C.authz_free(ref)

	prompt := "llmnet wants to install a model. Request " + code + "."
	start := time.Now()
	st := copyRight(ref, o.right, prompt, !o.noInteraction, false)
	detail := fmt.Sprintf("copy rights: %s after %s", statusText(st), time.Since(start).Round(time.Millisecond))
	return st == C.errAuthorizationSuccess, detail
}

func newCode() string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	var b [4]byte
	rand.Read(b[:])
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b[:2]) + "-" + string(b[2:])
}

func verifier(o options) error {
	if err := os.Remove(o.socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	l, err := net.Listen("unix", o.socket)
	if err != nil {
		return err
	}
	// Any local user may ask; only authentication approves.
	if err := os.Chmod(o.socket, 0o666); err != nil {
		return err
	}
	log.Printf("verifier uid %d listening on %s", os.Getuid(), o.socket)
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		var req request
		enc := json.NewEncoder(c)
		if err := json.NewDecoder(c).Decode(&req); err == nil {
			code := newCode()
			enc.Encode(reply{Code: code})
			ok, detail := approve(o, req.Form, code)
			log.Printf("request %s approved=%v %s", code, ok, detail)
			enc.Encode(reply{Done: true, Approved: ok, Detail: detail})
		}
		c.Close()
	}
}

func requester(o options) error {
	var ref C.AuthorizationRef
	var ext C.AuthorizationExternalForm
	if st := C.authz_new(&ref, &ext); st != C.errAuthorizationSuccess {
		return fmt.Errorf("create ref: %s", statusText(st))
	}
	defer C.authz_free(ref)
	form := C.GoBytes(unsafe.Pointer(&ext), C.int(unsafe.Sizeof(ext)))
	if o.forge {
		rand.Read(form)
	}
	if o.preauthorize {
		st := copyRight(ref, o.right, "Requester pre-authorizing.", true, false)
		log.Printf("requester acquires the right itself: %s", statusText(st))
	}
	for i := 1; i <= o.repeat; i++ {
		c, err := net.Dial("unix", o.socket)
		if err != nil {
			return err
		}
		if err := json.NewEncoder(c).Encode(request{Form: form}); err != nil {
			return err
		}
		dec := json.NewDecoder(bufio.NewReader(c))
		for {
			var r reply
			if err := dec.Decode(&r); err != nil {
				return err
			}
			if r.Done {
				log.Printf("ask %d: approved=%v %s", i, r.Approved, r.Detail)
				break
			}
			log.Printf("ask %d: request code %s", i, r.Code)
		}
		c.Close()
	}
	return nil
}
