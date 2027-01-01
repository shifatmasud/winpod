//go:build !windows

package main

func platformUITree(hwnd uintptr, depth, nodeLimit int) (*uiRawNode, int, bool, error) {
	return nil, 0, false, unsupported()
}

func platformHWNDForPID(pid int) (uintptr, bool) { return 0, false }
func platformForegroundHWND() uintptr            { return 0 }

// No UIA off Windows: semantic invoke reports "no pattern" so the
// caller falls back to coordinates (which the stub desktop then
// refuses honestly), and event subscription fails so waits use the
// named fallback recheck.
func platformInvoke(hwnd uintptr, target uiInvokeTarget) (string, bool, error) {
	return "", false, nil
}

func platformSubscribeUIEvents(hwnd uintptr) (uiEventSubscription, error) {
	return nil, unsupported()
}

func platformProbe(hwnd uintptr, target uiInvokeTarget) (string, bool, error) {
	return "", false, nil
}
