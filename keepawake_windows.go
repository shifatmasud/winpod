//go:build windows

package main

// Keep PC awake while controlling (DroidPod parity): a dedicated thread
// holds SetThreadExecutionState(ES_CONTINUOUS|ES_SYSTEM_REQUIRED|
// ES_DISPLAY_REQUIRED) while an agent is active, and releases it
// (ES_CONTINUOUS alone) the moment the toggle, pause, or activity says
// stop. The call is thread-scoped, so all calls happen on this one
// locked thread.

import "runtime"

var procSetThreadExecutionState = kernel32.NewProc("SetThreadExecutionState")

const (
	esContinuous      = 0x80000000
	esSystemRequired  = 0x00000001
	esDisplayRequired = 0x00000002
)

var keepAwakeRequests = make(chan bool, 1)

func init() {
	go func() {
		runtime.LockOSThread()
		current := false
		for want := range keepAwakeRequests {
			if want == current {
				continue
			}
			current = want
			flags := uintptr(esContinuous)
			if want {
				flags |= esSystemRequired | esDisplayRequired
			}
			procSetThreadExecutionState.Call(flags)
		}
	}()
}

func setKeepAwakePlatform(on bool) {
	select {
	case keepAwakeRequests <- on:
	default:
		// A newer request is already queued; replace it.
		select {
		case <-keepAwakeRequests:
		default:
		}
		select {
		case keepAwakeRequests <- on:
		default:
		}
	}
}
