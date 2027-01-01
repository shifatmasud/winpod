//go:build windows

package main

// UI Automation through raw COM. WinPod builds without cgo, so the COM
// interfaces are invoked directly through their vtables with syscall.SyscallN,
// the same technique go-ole uses. The vtable indexes below are taken from the
// Windows SDK UIAutomationClient interface definitions in exact declaration
// order; getting one wrong means calling the wrong method, so they are
// written with the interface method list next to them.
//
// Threading: UIA clients belong in the multithreaded apartment, so each tree
// walk locks the OS thread, initializes COM as MTA, walks, and unwinds.
// Elements are cross-process COM proxies: any call can fail because the
// element vanished mid-walk, and that is a normal outcome, not an error.

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	ole32    = syscall.NewLazyDLL("ole32.dll")
	oleaut32 = syscall.NewLazyDLL("oleaut32.dll")

	procCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	procCoUninitialize   = ole32.NewProc("CoUninitialize")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procSysFreeString    = oleaut32.NewProc("SysFreeString")
)

// guid is a COM GUID in memory order: the first three fields little-endian,
// the last eight bytes as written.
type guid [16]byte

func makeGUID(d1 uint32, d2, d3 uint16, b8 ...byte) guid {
	var g guid
	g[0], g[1], g[2], g[3] = byte(d1), byte(d1>>8), byte(d1>>16), byte(d1>>24)
	g[4], g[5] = byte(d2), byte(d2>>8)
	g[6], g[7] = byte(d3), byte(d3>>8)
	copy(g[8:], b8)
	return g
}

var (
	// {E22AD333-B25F-460C-83D0-0581107395C9}: the free-threaded UIA client
	// object, recommended over the original single-threaded one.
	clsidCUIAutomation8 = makeGUID(0xe22ad333, 0xb25f, 0x460c, 0x83, 0xd0, 0x05, 0x81, 0x10, 0x73, 0x95, 0xc9)
	// {FF48DBA4-60EF-4201-AA87-54103EEF594E}: legacy fallback.
	clsidCUIAutomation = makeGUID(0xff48dba4, 0x60ef, 0x4201, 0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e)
	// {30CBE57D-D9D0-452A-AB13-7AC5AC4825EE}
	iidIUIAutomation = makeGUID(0x30cbe57d, 0xd9d0, 0x452a, 0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee)
)

// uiaPtr launders a foreign memory address into a pointer without tripping
// the unsafeptr vet check. COM allocations are owned by the OLE allocator
// and pinned for the call duration, so dereferencing them is safe here.
func uiaPtr(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}

// uiaCall invokes vtable method index on a COM object. The return value is
// the raw eax/rax result; HRESULT readers should truncate to int32.
func uiaCall(obj unsafe.Pointer, index int, args ...uintptr) uintptr {
	vtable := *(*unsafe.Pointer)(obj)
	method := *(*unsafe.Pointer)(unsafe.Add(vtable, uintptr(index)*unsafe.Sizeof(uintptr(0))))
	argv := make([]uintptr, 0, len(args)+1)
	argv = append(argv, uintptr(obj))
	argv = append(argv, args...)
	r, _, _ := syscall.SyscallN(uintptr(method), argv...)
	return r
}

func uiaRelease(obj unsafe.Pointer) {
	if obj != nil {
		uiaCall(obj, 2) // IUnknown::Release
	}
}

func uiaHR(r uintptr) int32 { return int32(uint32(r)) }

// bstrString reads a length-prefixed COM BSTR. The byte length sits in the
// four bytes before the first character.
func bstrString(bstr uintptr) string {
	if bstr == 0 {
		return ""
	}
	p := uiaPtr(bstr)
	n := *(*uint32)(unsafe.Add(p, -4))
	if n == 0 || n > 1<<24 {
		return ""
	}
	units := unsafe.Slice((*uint16)(p), int(n)/2)
	return string(utf16.Decode(units))
}

// ---- IUIAutomation vtable indexes (after IUnknown 0-2) ----------------------

const (
	vUIA_GetRootElement       = 5
	vUIA_ElementFromHandle    = 6
	vUIA_GetControlViewWalker = 14
)

// ---- IUIAutomationElement vtable indexes ------------------------------------

const (
	vElem_CurrentProcessId           = 20
	vElem_CurrentControlType         = 21
	vElem_CurrentName                = 23
	vElem_CurrentHasKeyboardFocus    = 26
	vElem_CurrentIsKeyboardFocusable = 27
	vElem_CurrentIsEnabled           = 28
	vElem_CurrentAutomationId        = 29
	vElem_CurrentClassName           = 30
	vElem_CurrentIsControlElement    = 33
	vElem_CurrentIsPassword          = 35
	vElem_CurrentIsOffscreen         = 38
	vElem_CurrentBoundingRectangle   = 43
)

// ---- IUIAutomationTreeWalker vtable indexes ---------------------------------

const (
	vWalker_GetFirstChildElement  = 4
	vWalker_GetNextSiblingElement = 6
)

type uiaClient struct {
	automation unsafe.Pointer
	walker     unsafe.Pointer
}

// uiaStart initializes COM on the calling thread (which the caller must have
// locked) and creates the automation object plus its control-view walker.
func uiaStart() (*uiaClient, func(), error) {
	r, _, _ := procCoInitializeEx.Call(0, 0) // COINIT_MULTITHREADED
	hr := int32(uint32(r))
	if hr < 0 {
		return nil, nil, fmt.Errorf("could not initialize COM: HRESULT %#x", uint32(hr))
	}
	// COM initialization is reference counted per thread and every
	// successful CoInitializeEx must be balanced, including ones that
	// return S_FALSE because the thread was already initialized.
	cleanup := func() {
		procCoUninitialize.Call()
	}

	var automation uintptr
	created := false
	for _, clsid := range []guid{clsidCUIAutomation8, clsidCUIAutomation} {
		r, _, _ = procCoCreateInstance.Call(
			uintptr(unsafe.Pointer(&clsid)), 0, 1, // CLSCTX_INPROC_SERVER
			uintptr(unsafe.Pointer(&iidIUIAutomation)),
			uintptr(unsafe.Pointer(&automation)),
		)
		if int32(uint32(r)) >= 0 && automation != 0 {
			created = true
			break
		}
	}
	if !created {
		cleanup()
		return nil, nil, fmt.Errorf("could not create the UI Automation client object")
	}
	client := &uiaClient{automation: uiaPtr(automation)}

	var walker uintptr
	r = uiaCall(client.automation, vUIA_GetControlViewWalker, uintptr(unsafe.Pointer(&walker)))
	if uiaHR(r) < 0 || walker == 0 {
		uiaRelease(client.automation)
		cleanup()
		return nil, nil, fmt.Errorf("could not get the UIA control-view walker")
	}
	client.walker = uiaPtr(walker)

	done := func() {
		uiaRelease(client.walker)
		uiaRelease(client.automation)
		cleanup()
	}
	return client, done, nil
}

func uiaGetBSTR(el unsafe.Pointer, index int) string {
	var bstr uintptr
	r := uiaCall(el, index, uintptr(unsafe.Pointer(&bstr)))
	if uiaHR(r) < 0 {
		return ""
	}
	if bstr == 0 {
		return ""
	}
	s := bstrString(bstr)
	procSysFreeString.Call(bstr)
	return s
}

func uiaGetInt(el unsafe.Pointer, index int) (int, bool) {
	var v int32
	r := uiaCall(el, index, uintptr(unsafe.Pointer(&v)))
	if uiaHR(r) < 0 {
		return 0, false
	}
	return int(v), true
}

func uiaGetBool(el unsafe.Pointer, index int) bool {
	var v int32
	r := uiaCall(el, index, uintptr(unsafe.Pointer(&v)))
	return uiaHR(r) >= 0 && v != 0
}

// uiaReadElement extracts one node's properties. A vanished element fails
// every property call; failure here means the node is skipped, not that the
// walk fails.
func uiaReadElement(el unsafe.Pointer) (uiRawNode, bool) {
	var node uiRawNode
	ct, ok := uiaGetInt(el, vElem_CurrentControlType)
	if !ok {
		return node, false
	}
	node.ControlTypeID = ct
	node.Name = uiaGetBSTR(el, vElem_CurrentName)
	node.AutomationID = uiaGetBSTR(el, vElem_CurrentAutomationId)
	node.ClassName = uiaGetBSTR(el, vElem_CurrentClassName)
	var rc rect
	r := uiaCall(el, vElem_CurrentBoundingRectangle, uintptr(unsafe.Pointer(&rc)))
	if uiaHR(r) >= 0 {
		node.Bounds = &[4]int{int(rc.Left), int(rc.Top), int(rc.Right), int(rc.Bottom)}
	}
	node.Enabled = uiaGetBool(el, vElem_CurrentIsEnabled)
	node.Offscreen = uiaGetBool(el, vElem_CurrentIsOffscreen)
	node.Focused = uiaGetBool(el, vElem_CurrentHasKeyboardFocus)
	node.Focusable = uiaGetBool(el, vElem_CurrentIsKeyboardFocusable)
	node.Password = uiaGetBool(el, vElem_CurrentIsPassword)
	return node, true
}

// uiaWalkBudget bounds one tree walk in depth and total nodes.
type uiaWalkBudget struct {
	depth     int
	remaining int
	truncated bool
}

// uiaWalkChildren recursively reads the children of parent into out. The
// parent's own node is already counted by the caller.
func uiaWalkChildren(client *uiaClient, parent unsafe.Pointer, depth int, budget *uiaWalkBudget, out *[]uiRawNode) {
	if depth >= budget.depth || budget.remaining <= 0 {
		// Giving up on a branch is truncation only if the branch exists at
		// all, so probe for one child before returning.
		var probe uintptr
		r := uiaCall(client.walker, vWalker_GetFirstChildElement, uintptr(parent), uintptr(unsafe.Pointer(&probe)))
		if uiaHR(r) >= 0 && probe != 0 {
			uiaRelease(uiaPtr(probe))
			budget.truncated = true
		}
		return
	}
	var child uintptr
	r := uiaCall(client.walker, vWalker_GetFirstChildElement, uintptr(parent), uintptr(unsafe.Pointer(&child)))
	if uiaHR(r) < 0 {
		return
	}
	for child != 0 && budget.remaining > 0 {
		childEl := uiaPtr(child)
		if node, ok := uiaReadElement(childEl); ok {
			budget.remaining--
			var grandkids []uiRawNode
			uiaWalkChildren(client, childEl, depth+1, budget, &grandkids)
			node.Children = grandkids
			*out = append(*out, node)
		}
		var next uintptr
		r = uiaCall(client.walker, vWalker_GetNextSiblingElement, uintptr(childEl), uintptr(unsafe.Pointer(&next)))
		uiaRelease(childEl)
		if uiaHR(r) < 0 {
			break
		}
		child = next
	}
	if child != 0 && budget.remaining <= 0 {
		// The loop stopped because the budget ran out, not because the
		// siblings did. Release the sibling already fetched but uncounted.
		uiaRelease(uiaPtr(child))
		budget.truncated = true
	}
}

// platformUITree walks the UIA control-view tree of one window. hwnd 0 is
// impossible here because targeting resolution always produces a concrete
// window first.
func platformUITree(hwnd uintptr, depth, nodeLimit int) (*uiRawNode, int, bool, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	client, done, err := uiaStart()
	if err != nil {
		return nil, 0, false, &backendError{Outcome: outcomeNotSent, Code: "uia_unavailable", Msg: err.Error()}
	}
	defer done()

	var root uintptr
	r := uiaCall(client.automation, vUIA_ElementFromHandle, hwnd, uintptr(unsafe.Pointer(&root)))
	if uiaHR(r) < 0 || root == 0 {
		return nil, 0, false, nil
	}
	defer uiaRelease(uiaPtr(root))

	budget := &uiaWalkBudget{depth: depth, remaining: nodeLimit}
	rootNode, ok := uiaReadElement(uiaPtr(root))
	if !ok {
		return nil, 0, false, nil
	}
	budget.remaining--
	var children []uiRawNode
	uiaWalkChildren(client, uiaPtr(root), 1, budget, &children)
	rootNode.Children = children

	// Depth limiting cuts branches silently; surface it as truncation too.
	truncated := budget.truncated
	walked := nodeLimit - budget.remaining
	if walked < 0 {
		walked = 0
	}
	return &rootNode, walked, truncated, nil
}

func platformHWNDForPID(pid int) (uintptr, bool) {
	for _, w := range platformListWindows() {
		if w.PID == pid && w.HWND != 0 {
			return w.HWND, true
		}
	}
	return 0, false
}

func platformForegroundHWND() uintptr {
	hwnd, _, _ := procGetForegroundWindow.Call()
	return hwnd
}

// ---- Semantic invoke (InvokePattern first) ------------------------------
//
// Vtable indexes counted from the UIAutomationClient.idl declaration
// order (cross-checked against the indexes above, which the tree walk
// already relies on in production):
//   IUIAutomation: AddPropertyChangedEventHandlerNativeArray=34,
//     AddStructureChangedEventHandler=37, AddFocusChangedEventHandler=39,
//     RemoveAllEventHandlers=41.
//   IUIAutomationElement: GetCurrentPattern=16 (CurrentProcessId=20
//     anchors the count). Pattern interfaces put their action first
//     after IUnknown: Invoke/Toggle/Select are all index 3.

const (
	vUIA_AddPropertyChangedNative = 34
	vUIA_AddStructureChanged      = 37
	vUIA_AddFocusChanged          = 39
	vUIA_RemoveAllEventHandlers   = 41

	vElem_GetCurrentPattern = 16
	vPattern_Action         = 3 // Invoke / Toggle / Select

	patternInvoke        = 10000
	patternSelectionItem = 10010
	patternToggle        = 10015

	treeScopeSubtree = 7 // Element|Children|Descendants
)

// UIA property ids the event wait subscribes to.
var uiaWaitPropertyIDs = []int32{
	30005, // Name
	30008, // HasKeyboardFocus
	30010, // IsEnabled
	30045, // Value.Value
}

// platformInvoke re-finds the snapshot node in the live tree and acts
// through its control pattern: Invoke first, then Toggle, then
// SelectionItem.Select. No pattern = invoked=false (coordinate
// fallback); a pattern call that fails = outcomeUnknown error, never
// a blind coordinate retry. A node that vanished since the snapshot
// is target_gone, also not a coordinate click into whatever replaced
// it.
func platformInvoke(hwnd uintptr, target uiInvokeTarget) (string, bool, error) {
	return platformPattern(hwnd, target, true)
}

// platformProbe is speculative prep: which pattern a tap would use,
// checked without acting on the control.
func platformProbe(hwnd uintptr, target uiInvokeTarget) (string, bool, error) {
	return platformPattern(hwnd, target, false)
}

func platformPattern(hwnd uintptr, target uiInvokeTarget, act bool) (string, bool, error) {
	if hwnd == 0 {
		return "", false, nil
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	client, done, err := uiaStart()
	if err != nil {
		return "", false, &backendError{Outcome: outcomeNotSent, Code: "uia_unavailable", Msg: err.Error()}
	}
	defer done()

	var root uintptr
	r := uiaCall(client.automation, vUIA_ElementFromHandle, hwnd, uintptr(unsafe.Pointer(&root)))
	if uiaHR(r) < 0 || root == 0 {
		return "", false, notSent("target_gone", "the target window no longer exposes a UI Automation tree")
	}
	rootEl := uiaPtr(root)
	found := uiaFindSemantic(client, rootEl, target, 0, &uiaFindState{remaining: 5000})
	if found == nil {
		uiaRelease(rootEl)
		return "", false, notSent("target_gone",
			"target %q is no longer in the window's UI tree; re-observe before acting", target.Name)
	}
	defer func() {
		uiaRelease(found)
		if found != rootEl {
			uiaRelease(rootEl)
		}
	}()

	for _, p := range []struct {
		id     int
		method string
	}{
		{patternInvoke, "invoke"},
		{patternToggle, "toggle"},
		{patternSelectionItem, "select"},
	} {
		var pattern uintptr
		r := uiaCall(found, vElem_GetCurrentPattern, uintptr(p.id),
			uintptr(unsafe.Pointer(&pattern)))
		if uiaHR(r) < 0 || pattern == 0 {
			continue // pattern not supported: try the next one
		}
		if !act {
			uiaRelease(uiaPtr(pattern))
			return p.method, true, nil
		}
		hr := uiaHR(uiaCall(uiaPtr(pattern), vPattern_Action))
		uiaRelease(uiaPtr(pattern))
		if hr < 0 {
			return "", false, &backendError{Outcome: outcomeUnknown, Code: "invoke_failed",
				Msg: fmt.Sprintf("UIA %s pattern call failed (HRESULT %#x); the action may have landed, re-observe before retrying",
					p.method, uint32(hr))}
		}
		return p.method, true, nil
	}
	return "", false, nil
}

type uiaFindState struct {
	remaining int
	seen      int // matches of the identity base so far
}

// uiaIdentityBase mirrors flattenPodSnapshot's semantic key base, so
// occurrence counting here lands on the same node the snapshot named.
func uiaIdentityBase(node uiRawNode) string {
	ct, ok := uiaControlTypeNames[node.ControlTypeID]
	if !ok {
		ct = "unknown"
	}
	if node.AutomationID != "" {
		return "uia|id|" + node.AutomationID + "|" + ct
	}
	name := node.Name
	if node.Password {
		name = ""
	}
	return "uia|" + ct + "|" + node.ClassName + "|" + name
}

func uiaTargetBase(target uiInvokeTarget) string {
	if target.AutomationID != "" {
		return "uia|id|" + target.AutomationID + "|" + target.ControlType
	}
	return "uia|" + target.ControlType + "|" + target.ClassName + "|" + target.Name
}

// uiaFindSemantic DFS-walks the control view in snapshot order. It
// returns the found element with ownership transferred to the
// caller; the element passed in stays the caller's to release
// (unless it is the one returned).
func uiaFindSemantic(client *uiaClient, el unsafe.Pointer, target uiInvokeTarget, depth int, st *uiaFindState) unsafe.Pointer {
	if st.remaining <= 0 || depth > maxUITreeDepth {
		return nil
	}
	st.remaining--
	if node, ok := uiaReadElement(el); ok {
		if uiaIdentityBase(node) == uiaTargetBase(target) {
			if st.seen == target.Occurrence {
				return el
			}
			st.seen++
		}
	}
	var child uintptr
	r := uiaCall(client.walker, vWalker_GetFirstChildElement, uintptr(el), uintptr(unsafe.Pointer(&child)))
	if uiaHR(r) < 0 {
		return nil
	}
	for child != 0 && st.remaining > 0 {
		childEl := uiaPtr(child)
		if found := uiaFindSemantic(client, childEl, target, depth+1, st); found != nil {
			if found != childEl {
				uiaRelease(childEl)
			}
			return found
		}
		var next uintptr
		r = uiaCall(client.walker, vWalker_GetNextSiblingElement, uintptr(childEl), uintptr(unsafe.Pointer(&next)))
		uiaRelease(childEl)
		if uiaHR(r) < 0 {
			break
		}
		child = next
	}
	if child != 0 {
		uiaRelease(uiaPtr(child))
	}
	return nil
}

// ---- UIA event subscription ---------------------------------------------
//
// One handler COM object serves the structure/property/focus handler
// interfaces: all three are IUnknown + one Handle method at vtable
// index 3, and QueryInterface accepts each handler IID. The handler
// only coalesces wakeups into a buffered channel; condition checking
// stays in the wait loop's tree walk.

var (
	iidIUnknown     = makeGUID(0x00000000, 0x0000, 0x0000, 0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46)
	iidUIAEvent     = makeGUID(0x146c3c17, 0xf12e, 0x4e22, 0x8c, 0x27, 0xf8, 0x94, 0xb9, 0xb7, 0x9c, 0x69)
	iidUIAProperty  = makeGUID(0x40cd37d4, 0xc756, 0x4b0c, 0x8c, 0x6f, 0xbd, 0xdf, 0xee, 0xb1, 0x3b, 0x50)
	iidUIAStructure = makeGUID(0xe81d1b4e, 0x11c5, 0x42f8, 0x97, 0x54, 0xe7, 0x03, 0x6c, 0x79, 0xf0, 0x54)
	iidUIAFocus     = makeGUID(0xc270f6b5, 0x5c69, 0x4290, 0x97, 0x45, 0x7a, 0x7f, 0x97, 0x16, 0x94, 0x68)
)

type uiaHandlerVTable struct {
	queryInterface uintptr
	addRef         uintptr
	release        uintptr
	handle         uintptr
}

type uiaEventHandler struct {
	vtable *uiaHandlerVTable
	refs   int32
	events chan struct{}
}

var (
	uiaHandlerVTableOnce sync.Once
	uiaHandlerVTableInst *uiaHandlerVTable
	// Live handlers stay registered here until their subscription
	// goroutine has removed the UIA registration and a grace period
	// has passed, so an in-flight callback can never touch a freed
	// handler.
	uiaLiveHandlers sync.Map // *uiaEventHandler -> struct{}
)

func uiaHandlerVTablePtr() *uiaHandlerVTable {
	uiaHandlerVTableOnce.Do(func() {
		uiaHandlerVTableInst = &uiaHandlerVTable{
			queryInterface: syscall.NewCallback(uiaHandlerQueryInterface),
			addRef:         syscall.NewCallback(uiaHandlerAddRef),
			release:        syscall.NewCallback(uiaHandlerRelease),
			handle:         syscall.NewCallback(uiaHandlerHandle),
		}
	})
	return uiaHandlerVTableInst
}

func uiaHandlerFromThis(this uintptr) *uiaEventHandler {
	return (*uiaEventHandler)(uiaPtr(this))
}

func uiaHandlerQueryInterface(this, riid, ppv uintptr) uintptr {
	if ppv == 0 {
		return 0x80004003 // E_POINTER
	}
	out := (*uintptr)(uiaPtr(ppv))
	if riid == 0 {
		*out = 0
		return 0x80004003
	}
	asked := *(*guid)(uiaPtr(riid))
	for _, iid := range []guid{iidIUnknown, iidUIAEvent, iidUIAProperty, iidUIAStructure, iidUIAFocus} {
		if asked == iid {
			*out = this
			uiaHandlerAddRef(this)
			return 0 // S_OK
		}
	}
	*out = 0
	return 0x80004002 // E_NOINTERFACE
}

func uiaHandlerAddRef(this uintptr) uintptr {
	h := uiaHandlerFromThis(this)
	return uintptr(atomic.AddInt32(&h.refs, 1))
}

func uiaHandlerRelease(this uintptr) uintptr {
	h := uiaHandlerFromThis(this)
	return uintptr(atomic.AddInt32(&h.refs, -1))
}

// uiaHandlerHandle covers all three Handle signatures; unused
// argument slots are ignored. It must never block: wakeups coalesce.
func uiaHandlerHandle(this, sender, a, b, c uintptr) uintptr {
	h := uiaHandlerFromThis(this)
	select {
	case h.events <- struct{}{}:
	default:
	}
	return 0 // S_OK
}

type uiaSubscription struct {
	events chan struct{}
	done   chan struct{}
	once   sync.Once
}

func (s *uiaSubscription) Events() <-chan struct{} { return s.events }
func (s *uiaSubscription) Close() {
	s.once.Do(func() { close(s.done) })
}

// platformSubscribeUIEvents registers structure/property handlers on
// the window subtree plus a global focus handler, on a dedicated
// MTA thread that owns the registration until Close. Registration
// failure is reported synchronously so the wait can fall back
// honestly instead of sleeping on a dead subscription.
func platformSubscribeUIEvents(hwnd uintptr) (uiEventSubscription, error) {
	if hwnd == 0 {
		return nil, fmt.Errorf("no window to subscribe to")
	}
	sub := &uiaSubscription{events: make(chan struct{}, 1), done: make(chan struct{})}
	handler := &uiaEventHandler{vtable: uiaHandlerVTablePtr(), refs: 1, events: sub.events}
	uiaLiveHandlers.Store(handler, struct{}{})
	ready := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer func() {
			// Grace for in-flight callbacks after removal, then the
			// handler may be collected.
			time.Sleep(100 * time.Millisecond)
			uiaLiveHandlers.Delete(handler)
		}()
		client, done, err := uiaStart()
		if err != nil {
			ready <- err
			return
		}
		defer done()
		var root uintptr
		r := uiaCall(client.automation, vUIA_ElementFromHandle, hwnd, uintptr(unsafe.Pointer(&root)))
		if uiaHR(r) < 0 || root == 0 {
			ready <- fmt.Errorf("target window exposes no UI Automation tree")
			return
		}
		defer uiaRelease(uiaPtr(root))
		handlerPtr := uintptr(unsafe.Pointer(handler))
		r = uiaCall(client.automation, vUIA_AddStructureChanged,
			root, treeScopeSubtree, 0, handlerPtr)
		if uiaHR(r) < 0 {
			ready <- fmt.Errorf("AddStructureChangedEventHandler failed: HRESULT %#x", uint32(uiaHR(r)))
			return
		}
		// Property + focus are best-effort widening: structure alone
		// already wakes on nodes appearing/disappearing.
		_ = uiaCall(client.automation, vUIA_AddPropertyChangedNative,
			root, treeScopeSubtree, 0, handlerPtr,
			uintptr(unsafe.Pointer(&uiaWaitPropertyIDs[0])), uintptr(len(uiaWaitPropertyIDs)))
		_ = uiaCall(client.automation, vUIA_AddFocusChanged, 0, handlerPtr)
		ready <- nil
		<-sub.done
		_ = uiaCall(client.automation, vUIA_RemoveAllEventHandlers)
	}()
	select {
	case err := <-ready:
		if err != nil {
			return nil, err
		}
		return sub, nil
	case <-time.After(5 * time.Second):
		sub.Close()
		return nil, fmt.Errorf("UIA event registration timed out")
	}
}
