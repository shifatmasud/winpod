package main

// mcpInstructionsBase is sent once at initialize with the current
// network mode appended, so agents see the mode without any skill.
const mcpInstructionsBase = "WinPod drives a real Windows PC. " +
	"See with pc_screenshot or pc_ui_tree (exact bounds), act with pc_click x/y in screen pixels (scale image points by screen/image size). " +
	"Control tools return `outcome`: `sent`, `not_sent` (fix error_code/hint, retry) or `unknown` (check pc_screenshot/pc_status.last_actions, never blindly resend). " +
	"pc_type types at focus without replacing text; clear first (pc_click, pc_key ctrl+a). Long text: pc_clipboard_set then pc_key ctrl+v. " +
	"Use pc_wait/pc_list_windows instead of polling, pc_window_* with handles instead of dragging, pc_window_focus before typing into a background window. " +
	"For whole flows prefer PodLink: pc_observe once (snapshot+seq), pc_run one local script of semantic intents (UIA event waits, InvokePattern-first taps, no settle), pass since_seq for diffs; pc_screencast is latest-JPEG ack/drop-old; pc_interrupt revokes the lease and halts a script. " +
	"A locked PC cannot be driven; ask the user to unlock it."

type toolSpec struct {
	action   string
	mutating bool
	// capability is the fine-grained scope family the tool belongs to.
	// Server-side enforcement checks it against the token's scope, so a
	// client approved for one family cannot reach another family's tools
	// even though it can see them in code or documentation.
	capability string
	screen     screenUse
}

var toolActions = map[string]toolSpec{
	"pc_status":            {"status", false, scopeScreen, screenNone},
	"pc_screenshot":        {"screenshot", false, scopeScreen, screenRead},
	"pc_list_windows":      {"list_windows", false, scopeScreen, screenNone},
	"pc_wait":              {"wait", false, scopeScreen, screenRead},
	"pc_click":             {"click", true, scopeInput, screenControl},
	"pc_type":              {"type", true, scopeInput, screenControl},
	"pc_key":               {"key", true, scopeInput, screenControl},
	"pc_scroll":            {"scroll", true, scopeInput, screenControl},
	"pc_open_app":          {"open_app", true, scopeInput, screenControl},
	"pc_open_url":          {"open_url", true, scopeInput, screenControl},
	"pc_window_maximize":   {windowMaximize, true, scopeWindows, screenControl},
	"pc_window_minimize":   {windowMinimize, true, scopeWindows, screenControl},
	"pc_window_move":       {windowMove, true, scopeWindows, screenControl},
	"pc_window_resize":     {windowResize, true, scopeWindows, screenControl},
	"pc_window_close":      {windowClose, true, scopeWindows, screenControl},
	"pc_window_terminate":  {windowTerminate, true, scopeWindows, screenControl},
	"pc_window_focus":      {windowFocus, true, scopeWindows, screenControl},
	"pc_system_info":       {"system_info", false, scopeSystem, screenNone},
	"pc_file_list":         {"file_list", false, scopeFiles, screenNone},
	"pc_file_copy":         {"file_copy", true, scopeFiles, screenNone},
	"pc_file_move":         {"file_move", true, scopeFiles, screenNone},
	"pc_file_rename":       {"file_rename", true, scopeFiles, screenNone},
	"pc_file_delete":       {"file_delete", true, scopeFiles, screenNone},
	"pc_file_upload":       {"file_upload", true, scopeFiles, screenNone},
	"pc_file_download":     {"file_download", false, scopeFiles, screenNone},
	"pc_file_transfer_url": {"file_transfer_url", false, scopeFiles, screenNone},
	"pc_clipboard_get":     {"clipboard_get", false, scopeClipboard, screenNone},
	"pc_clipboard_set":     {"clipboard_set", true, scopeClipboard, screenControl},
	"pc_process_list":      {"process_list", false, scopeProcesses, screenNone},
	"pc_ui_tree":           {"ui_tree", false, scopeUI, screenNone},
	"pc_ui_find":           {"ui_find", false, scopeUI, screenNone},
	// PodLink realtime (docs/PODLINK.md). pc_run reads the tree, so its
	// capability is pc:ui; input steps additionally require pc:input,
	// enforced in backendRun before anything is sent. pc_interrupt
	// bypasses the screen lease (screenNone) so it can land while a
	// script holds it.
	"pc_observe":    {"observe", false, scopeUI, screenRead},
	"pc_run":        {"run", true, scopeUI, screenControl},
	"pc_screencast": {"screencast", false, scopeScreen, screenRead},
	"pc_interrupt":  {"interrupt", true, scopeInput, screenNone},
}

// toolsForScope is the tool list for a token: exactly the families its
// scope allows, nothing more. Hiding what a token cannot call is what
// keeps narrow-scope clients honest, but the list is only a convenience -
// the same check runs again at dispatch time.
func toolsForScope(storedScope string) []map[string]any {
	var out []map[string]any
	for _, tool := range mcpTools {
		name, _ := tool["name"].(string)
		if spec, ok := toolActions[name]; ok && capabilityAllowed(storedScope, spec.capability) {
			out = append(out, tool)
		}
	}
	return out
}

func schema(required []string, props map[string]any) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func prop(typ, desc string) map[string]any {
	p := map[string]any{"type": typ}
	if desc != "" {
		p["description"] = desc
	}
	return p
}

func enumProp(desc string, values ...string) map[string]any {
	p := prop("string", desc)
	p["enum"] = values
	return p
}

func windowTargetProps(extra map[string]any) map[string]any {
	props := map[string]any{
		"handle": prop("string", "Exact window handle returned by pc_list_windows (preferred, for example \"0x120af\"). Handles are stable only while that window exists. May be combined with pid/title as an extra check, especially before close or terminate."),
		"pid":    prop("integer", "Process ID from pc_list_windows. With no handle, pid alone or pid plus title may be used; a unique match is required."),
		"title":  prop("string", "Case-insensitive window title substring from pc_list_windows. Ambiguous matches are rejected; use handle for exact targeting."),
	}
	for k, v := range extra {
		props[k] = v
	}
	return props
}

var mcpTools = []map[string]any{
	{
		"name":        "pc_status",
		"description": "PC state: hostname, os_version, screen_size, is_locked, cursor position, foreground window (handle, title, process, pid), network_mode, funnel_ready, tailscale_online, screen_lease (present while a client holds the screen lease), transport {kind: direct|relay, via: lan|tailnet|derp|funnel, rtt_ms, direct_endpoints[] (try before the relay), persistent_channels}, keep_awake {active, lease_active, policy: lease_only}, podlink.tree freshness {snapshot_age_ms, diff_fresh}, issues[] when something needs the user (e.g. the PC is locked), and last_actions (the 5 most recent inputs with their outcome). Read last_actions after an `unknown` outcome before retrying.",
		"inputSchema": schema(nil, map[string]any{}),
	},
	{
		"name":        "pc_system_info",
		"description": "Detailed host information: Windows name/build/display_version, CPU model and logical cores, memory total/available/in-use, uptime, per-fixed-drive free space, network interfaces with addresses, and the monitor topology (count, per-monitor bounds/work area in screen pixels, DPI scale). Also explains how displays map to the coordinate space pc_click/pc_screenshot use. Requires the pc:system scope: hardware details, drive layout and network interfaces are host reconnaissance, so pc:read alone does not reach it.",
		"inputSchema": schema(nil, map[string]any{}),
	},
	{
		"name":        "pc_screenshot",
		"description": "JPEG of the primary display. This is how you see the screen; pc_ui_tree gives exact control bounds. The result reports screen_width/height and image_width/height; pc_click x/y are screen pixels, so scale a point seen in the image by screen/image size. Refused while the PC is locked or the WinPod console is in the foreground.",
		"inputSchema": schema(nil, map[string]any{
			"max_width": prop("integer", "Max width in pixels (default 1280, 320-1920)."),
			"quality":   prop("integer", "JPEG quality 30-95 (default 75)."),
		}),
	},
	{
		"name":        "pc_list_windows",
		"description": "Visible top-level windows: handle, title, process name, pid, bounds [left,top,right,bottom] in screen pixels, minimized/maximized state, and which one is in the foreground. Use handle with the pc_window_* tools; it is stable only while that window exists.",
		"inputSchema": schema(nil, map[string]any{}),
	},
	{
		"name":        "pc_wait",
		"description": "Wait up to timeout_ms until a window whose title contains text exists, then report matched and the foreground window. matched:false with budget_exhausted:true means it timed out. Use this instead of polling pc_list_windows or pc_screenshot.",
		"inputSchema": schema(nil, map[string]any{
			"text":       prop("string", "Window title substring that must exist."),
			"timeout_ms": prop("integer", "Default 5000, max 10000."),
		}),
	},
	{
		"name":        "pc_file_list",
		"description": "List entries in one directory on the PC. Requires the pc:files scope (or pc:control). Paths must be absolute. Returns name, path, type (file/directory/other), size for files and modified_ms, with truncation past max_entries.",
		"inputSchema": schema([]string{"path"}, map[string]any{
			"path":        prop("string", "Absolute directory path on the remote PC."),
			"max_entries": prop("integer", "Default 500, maximum 5000."),
		}),
	},
	{
		"name":        "pc_clipboard_get",
		"description": "Read the PC clipboard. Requires the pc:clipboard scope because clipboard contents often hold secrets. Returns has_text, the present clipboard formats, the clipboard sequence number (changes on every clipboard update, useful for detecting copy/paste progress), and for text the full length in chars/bytes plus a SHA-256. Content is included by default up to max_bytes with a truncated flag; include_content:false returns metadata only. Non-text clipboards report has_text:false with the format list.",
		"inputSchema": schema(nil, map[string]any{
			"max_bytes":       prop("integer", "Returned-text limit in UTF-8 bytes: default 256 KiB, maximum 4 MiB."),
			"include_content": prop("boolean", "Include the clipboard text (default true). Set false for a metadata-only check."),
		}),
	},
	{
		"name":        "pc_clipboard_set",
		"description": "Replace the PC clipboard with Unicode text. This is how you paste long or complex text: set the clipboard, click the target field, then pc_key ctrl+v. Takes part in the screen-control lease because pasting is part of interactive control. Maximum text size is 4 MiB. Returns the new clipboard sequence number.",
		"inputSchema": schema([]string{"text"}, map[string]any{
			"text": prop("string", "Unicode text to place on the clipboard; may be empty."),
		}),
	},
	{
		"name":        "pc_process_list",
		"description": "List running processes on the PC: pid, parent pid, exe name and path, thread count, working-set memory, plus the count and titles of their visible windows. Use it to tell whether an app launched, is still alive, hung or spawned multiple processes. Protected or elevated processes show access_denied:true with reduced fields instead of failing the list. Requires the pc:processes scope (or pc:control).",
		"inputSchema": schema(nil, map[string]any{
			"name":        prop("string", "Case-insensitive exe name substring filter."),
			"pid":         prop("integer", "Only this process id."),
			"has_windows": prop("boolean", "Keep only processes with (true) or without (false) visible windows."),
			"max_entries": prop("integer", "Default 500, maximum 5000."),
		}),
	},
	{
		"name":        "pc_file_copy",
		"description": "Copy a file or folder to destination_path, which is the final target path rather than just its parent. overwrite:false (default) fails if the target exists; overwrite:true replaces conflicting files and merges folders without deleting extra destination files. Symlinks/reparse points are not copied. The whole source is validated before copying starts.",
		"inputSchema": schema([]string{"source_path", "destination_path"}, map[string]any{
			"source_path":      prop("string", "Absolute source file or folder path."),
			"destination_path": prop("string", "Absolute final target path."),
			"overwrite":        prop("boolean", "Replace conflicting files / merge folders."),
			"create_parents":   prop("boolean", "Create missing destination parent folders."),
		}),
	},
	{
		"name":        "pc_file_move",
		"description": "Move a file or folder to destination_path, including across drives when needed. overwrite:false (default) fails if the target exists. overwrite:true can replace an existing file, but existing folders are never overwritten or merged. Symlinks/reparse points are not supported by the cross-drive fallback.",
		"inputSchema": schema([]string{"source_path", "destination_path"}, map[string]any{
			"source_path":      prop("string", "Absolute source file or folder path."),
			"destination_path": prop("string", "Absolute final target path."),
			"overwrite":        prop("boolean", "Replace an existing target file."),
			"create_parents":   prop("boolean", "Create missing destination parent folders."),
		}),
	},
	{
		"name":        "pc_file_rename",
		"description": "Rename a file or folder within its current folder. new_name must be only the new base name, not a path. overwrite:false (default) fails if that name already exists; overwrite:true can replace an existing file but not a folder.",
		"inputSchema": schema([]string{"path", "new_name"}, map[string]any{
			"path":      prop("string", "Absolute path of the file or folder to rename."),
			"new_name":  prop("string", "New base name, without slashes."),
			"overwrite": prop("boolean", "Replace an existing target file."),
		}),
	},
	{
		"name":        "pc_file_delete",
		"description": "Delete a file or folder. This is destructive: confirm:true is always required, and a non-empty folder also requires recursive:true. Filesystem roots, the user's home folder and protected operating-system paths are refused. Returns how many entries were removed.",
		"inputSchema": schema([]string{"path", "confirm"}, map[string]any{
			"path":      prop("string", "Absolute file or folder path."),
			"recursive": prop("boolean", "Required when deleting a non-empty folder."),
			"confirm":   prop("boolean", "Must be true; confirms destructive deletion."),
		}),
	},
	{
		"name":        "pc_file_upload",
		"description": "Upload one file or one folder to the PC. Provide exactly one source: content_base64 (raw file bytes) or archive_base64 (a zip archive whose contents become the folder at destination_path) for inline transfers, or source_path / source_archive_path (a file or zip archive already on the PC) to avoid base64 round-trips when the content is local. Maximum decoded transfer size is 64 MiB. overwrite:false (default) conflicts if destination_path exists; overwrite:true replaces files and merges folder contents without deleting extras. Zip extraction rejects traversal paths and symlinks. create_parents defaults to true.",
		"inputSchema": schema([]string{"destination_path"}, map[string]any{
			"destination_path":    prop("string", "Absolute final target path."),
			"content_base64":      prop("string", "Standard base64 bytes for a single file."),
			"archive_base64":      prop("string", "Standard base64 zip archive for a folder."),
			"source_path":         prop("string", "Absolute path of a file already on the PC, uploaded as a single file instead of content_base64."),
			"source_archive_path": prop("string", "Absolute path of a zip archive already on the PC, extracted as a folder instead of archive_base64."),
			"overwrite":           prop("boolean", "Replace files / merge folder contents."),
			"create_parents":      prop("boolean", "Create missing parent folders (default true)."),
		}),
	},
	{
		"name":        "pc_file_download",
		"description": "Download a file or folder from the PC. Files return content_base64; folders are zipped recursively and return archive_base64. With destination_path the file (or zip archive for a folder) is instead written atomically to that path on the PC and no base64 content is returned, which avoids large inline transfers when the MCP client shares the filesystem. The default decoded size limit is 4 MiB; max_bytes can raise it to 64 MiB. Symlinks/reparse points are unsupported. Returns sha256 for integrity verification.",
		"inputSchema": schema([]string{"path"}, map[string]any{
			"path":             prop("string", "Absolute file or folder path."),
			"max_bytes":        prop("integer", "Decoded transfer-size limit: default 4 MiB, maximum 64 MiB."),
			"destination_path": prop("string", "Absolute path on the PC to write the file or zip archive to instead of returning base64."),
			"overwrite":        prop("boolean", "Replace an existing destination file."),
			"create_parents":   prop("boolean", "Create missing destination parent folders (default true)."),
		}),
	},
	{
		"name":        "pc_file_transfer_url",
		"description": "Mint a one-shot URL for streaming one file to or from the PC without base64 round-trips. Returns a URL and its method: PUT streams request-body bytes to path, GET streams the file back (with Range support for resumed downloads). The URL is bound to that method and path, is not capped by the 64 MiB MCP transfer limit (uploads cap at 8 GiB), and expires after 10 minutes or first use - mint a fresh one when it lapses. Requires the pc:files scope (or pc:control); the bearer token itself may also PUT/GET /files?path= directly. overwrite:false (default) fails if an upload destination exists; create_parents defaults to true.",
		"inputSchema": schema([]string{"direction", "path"}, map[string]any{
			"direction":      enumProp("Which way the bytes flow.", "upload", "download"),
			"path":           prop("string", "Absolute file path on the PC - the upload destination or the download source."),
			"overwrite":      prop("boolean", "Upload only: replace an existing destination file."),
			"create_parents": prop("boolean", "Upload only: create missing destination parent folders (default true)."),
		}),
	},
	{
		"name":        "pc_ui_tree",
		"description": "Read the UI Automation tree of a window: control names, automation ids, control types, bounding rectangles in screen pixels, enabled/focused/offscreen state, as one ephemeral snapshot. Far more reliable than screenshots for finding what to click - bounds survive occlusion, themes and scaling. Requires the pc:ui scope (or pc:control) because the tree can expose content scrolled out of view.",
		"inputSchema": schema(nil, map[string]any{
			"handle":    prop("string", "Window handle from pc_list_windows (hex or decimal). Defaults to the foreground window."),
			"pid":       prop("integer", "Target the first visible top-level window of this process instead."),
			"max_depth": prop("integer", "Tree depth cap, default 8, maximum 20."),
			"max_nodes": prop("integer", "Total node cap, default 500, maximum 2000."),
			"max_bytes": prop("integer", "Response size cap in bytes, default 128 KiB, maximum 512 KiB. Oversized trees are pruned deepest-first and reported in pruned_nodes."),
		}),
	},
	{
		"name":        "pc_ui_find",
		"description": "Find controls in the UI Automation tree by name substring, exact automation_id, control_type (button, edit, checkbox, ...) or class_name substring. Returns flat matches with their bounds and snapshot paths. Requires the pc:ui scope (or pc:control).",
		"inputSchema": schema(nil, map[string]any{
			"name":          prop("string", "Case-insensitive substring of the control name."),
			"automation_id": prop("string", "Exact automation id (case-insensitive)."),
			"control_type":  prop("string", "Exact control type, e.g. button, edit, checkbox, combobox, menuitem, tabitem, document."),
			"class_name":    prop("string", "Case-insensitive substring of the window class name."),
			"handle":        prop("string", "Window handle from pc_list_windows (hex or decimal). Defaults to the foreground window."),
			"pid":           prop("integer", "Target the first visible top-level window of this process instead."),
			"max_depth":     prop("integer", "Tree depth cap, default 8, maximum 20."),
			"max_nodes":     prop("integer", "Total node cap, default 500, maximum 2000."),
			"max_bytes":     prop("integer", "Response size cap in bytes, default 128 KiB, maximum 512 KiB. Oversized match lists are truncated and reported in pruned_matches."),
		}),
	},
	{
		"name":        "pc_click",
		"description": "Move the mouse to x/y (screen pixels, as reported by pc_status.screen_size) and click, delivered exactly once. Returns the foreground window after a short settle.",
		"inputSchema": schema([]string{"x", "y"}, map[string]any{
			"x":            prop("integer", ""),
			"y":            prop("integer", ""),
			"button":       enumProp("Default left.", "left", "right", "middle"),
			"double_click": prop("boolean", ""),
		}),
	},
	{
		"name":        "pc_type",
		"description": "Type text at the current keyboard focus (any Unicode text, sent as Unicode key events). Existing text is NOT replaced: click the field first, and clear it with pc_key ctrl+a then Backspace if needed. submit:true presses Enter after typing; text may be omitted to submit only.",
		"inputSchema": schema(nil, map[string]any{
			"text":   prop("string", "Text to enter. Optional when submit is true."),
			"submit": prop("boolean", "Press Enter after typing."),
		}),
	},
	{
		"name":        "pc_key",
		"description": "Press a key or combo, e.g. \"enter\", \"esc\", \"ctrl+c\", \"alt+tab\", \"win\", \"ctrl+shift+esc\", \"f5\". Letters, digits and punctuation work as single keys; named keys include tab, space, backspace, delete, home, end, pageup, pagedown, arrows and f1-f12.",
		"inputSchema": schema([]string{"key"}, map[string]any{
			"key": prop("string", ""),
		}),
	},
	{
		"name":        "pc_scroll",
		"description": "Mouse-wheel scroll at x/y (default: current cursor position). delta is in wheel notches: negative scrolls down (content up), positive scrolls up; or use direction. horizontal:true scrolls sideways.",
		"inputSchema": schema(nil, map[string]any{
			"x":          prop("integer", "Default: cursor position."),
			"y":          prop("integer", ""),
			"delta":      prop("integer", "Wheel notches, e.g. -3 for three notches down. Overrides direction."),
			"direction":  enumProp("Default down (3 notches).", "down", "up", "left", "right"),
			"horizontal": prop("boolean", ""),
		}),
	},
	{
		"name":        "pc_open_app",
		"description": "Launch an app by name or path through the Windows shell (e.g. \"notepad\", \"chrome\", \"C:\\\\Program Files\\\\...\\\\app.exe\", optionally with arguments after the program name) and report the foreground window once it settles. A locked PC gives not_sent / device_locked.",
		"inputSchema": schema([]string{"app"}, map[string]any{
			"app": prop("string", ""),
		}),
	},
	{
		"name":        "pc_open_url",
		"description": "Open an http(s) URL in the PC's default browser and report the foreground window once it settles.",
		"inputSchema": schema([]string{"url"}, map[string]any{
			"url": prop("string", ""),
		}),
	},
	{
		"name":        "pc_window_focus",
		"description": "Activate one visible top-level window and bring it to the foreground before keyboard or mouse input. Target it with handle (preferred), or uniquely with pid and/or title. Minimized windows are restored first. Windows can refuse foreground activation while menus are active or a protected/elevated app has focus; the result reports verified focus state.",
		"inputSchema": schema(nil, windowTargetProps(nil)),
	},
	{
		"name":        "pc_window_maximize",
		"description": "Maximize one visible top-level window. Target it with the exact handle from pc_list_windows (preferred), or uniquely with pid and/or title. Returns the before/after state and verified:false if the application does not reach the requested state.",
		"inputSchema": schema(nil, windowTargetProps(nil)),
	},
	{
		"name":        "pc_window_minimize",
		"description": "Minimize one visible top-level window. Target it with the exact handle from pc_list_windows (preferred), or uniquely with pid and/or title. This can minimize the WinPod console safely, but cannot close or terminate WinPod itself.",
		"inputSchema": schema(nil, windowTargetProps(nil)),
	},
	{
		"name":        "pc_window_move",
		"description": "Move one visible top-level window to x/y screen coordinates, keeping its current size. Minimized or maximized windows are restored first because Windows cannot otherwise reposition them. Target with handle (preferred), or uniquely with pid and/or title.",
		"inputSchema": schema([]string{"x", "y"}, windowTargetProps(map[string]any{
			"x": prop("integer", "New left edge in screen pixels (-32000 to 32000; negative values are valid on multi-monitor systems)."),
			"y": prop("integer", "New top edge in screen pixels (-32000 to 32000)."),
		})),
	},
	{
		"name":        "pc_window_resize",
		"description": "Resize one visible top-level window to width/height in screen pixels, keeping its current position. Minimized or maximized windows are restored first. Applications may enforce minimum, maximum, or fixed sizes; verified:false means the requested size did not stick.",
		"inputSchema": schema([]string{"width", "height"}, windowTargetProps(map[string]any{
			"width":  prop("integer", "New width in screen pixels (1-10000)."),
			"height": prop("integer", "New height in screen pixels (1-10000)."),
		})),
	},
	{
		"name":        "pc_window_close",
		"description": "Ask one window to close normally by sending WM_CLOSE. This is cooperative: the application may save, show an unsaved-work prompt, or ignore it. closed:true means the window was gone shortly after the request. This is never a forceful kill; use pc_window_terminate only when process termination is intended.",
		"inputSchema": schema(nil, windowTargetProps(nil)),
	},
	{
		"name":        "pc_window_terminate",
		"description": "Forcefully terminate the entire process that owns the target window. This is separate from pc_window_close, can discard unsaved data in every window of that process, and requires confirm:true. Critical Windows processes and WinPod itself are refused.",
		"inputSchema": schema([]string{"confirm"}, windowTargetProps(map[string]any{
			"confirm": prop("boolean", "Must be true to confirm forceful process termination and possible data loss."),
		})),
	},
	{
		"name":        "pc_observe",
		"description": "PodLink state plane: UIA semantic tree snapshot once, then diffs. First call returns {type:snapshot, seq, elements:[{key,ref,name,automation_id,control_type,bounds,x,y,enabled,focused}]}; pass since_seq back for {type:diff, seq, base_seq, added, removed, changed}. Stale since_seq, a window change or an oversized diff returns a resync snapshot instead of guessing. Password names are redacted; a locked/sensitive/console screen publishes an empty resync. Requires pc:ui (or pc:control).",
		"inputSchema": schema(nil, map[string]any{
			"since_seq": prop("integer", "Seq from the last pc_observe/pc_run result you hold. Omit for a snapshot."),
			"handle":    prop("string", "Window handle from pc_list_windows. Defaults to the foreground window."),
			"pid":       prop("integer", "Target the first visible top-level window of this process instead."),
			"max_depth": prop("integer", "Tree depth cap, default 8, maximum 20."),
			"max_nodes": prop("integer", "Total node cap, default 500, maximum 2000."),
		}),
	},
	{
		"name":        "pc_run",
		"description": "PodLink control plane: run one local script of semantic intents on the PC under the screen lease, in one model turn. Steps: tap/click, type (submit optional, text never echoed), key, scroll, open_app, open_url, wait, assert, prep (speculative, reversible only: resolve+probe a target, delivers nothing), read. Target = {name} or {automation_id} or {control_type} or {ref} (uniqueness enforced) or {x,y} fallback. Tap/click acts through the UIA InvokePattern first (then Toggle/SelectionItem; result via names the path), coordinates only as fallback. Waits wake on UIA structure/property/focus events, never settle sleeps or polling (result wait names event vs fallback_poll). Divergence (missing/ambiguous target, wait timeout, lease loss) stops the script and returns failed_step, error_code, outcome and the final observe diff; consequential input is never blind-retried. Requires pc:ui, and input steps also pc:input (pc:control covers both).",
		"inputSchema": schema([]string{"steps"}, map[string]any{
			"steps":     map[string]any{"type": "array", "items": map[string]any{"type": "object"}, "description": "Up to 100 steps, e.g. [{intent:type,target:{name:Search},text:cats,submit:true},{intent:wait,text:results,timeout_ms:5000},{intent:read}]."},
			"since_seq": prop("integer", "Seq you hold; the result's observe field is the diff from it."),
			"handle":    prop("string", "Window handle to observe/target. Defaults to foreground."),
			"pid":       prop("integer", "Target the first visible top-level window of this process instead."),
		}),
	},
	{
		"name":        "pc_screencast",
		"description": "PodLink video plane: latest-JPEG frames for human eyes. action start|stop|frame|ack|status. Frames are acked (frame hands out and acks; or pass ack_seq): capture backs off while a frame is unacked and drops it after 1s instead of queueing stale frames (bounded queue 2, drop-old, latest-wins). frame returns the newest JPEG as an image plus seq/age_ms/dropped. fps default 5, max 15. Requires pc:screen (pc:read/pc:control cover it). Pause/revoke/interrupt stop it.",
		"inputSchema": schema(nil, map[string]any{
			"action":    enumProp("Default status.", "start", "stop", "frame", "ack", "status"),
			"fps":       prop("integer", "Start only: frames per second, default 5, max 15."),
			"max_width": prop("integer", "Start only: max frame width, default 960."),
			"quality":   prop("integer", "Start only: JPEG quality, default 60."),
			"since_seq": prop("integer", "Frame only: wait for a frame newer than this seq."),
			"wait_ms":   prop("integer", "Frame only: wait budget, default 1000, max 5000."),
			"ack_seq":   prop("integer", "Ack this frame seq (frame/ack actions)."),
		}),
	},
	{
		"name":        "pc_interrupt",
		"description": "PodLink presence kill switch: revoke the screen lease, halt a running pc_run before its next input, stop screencast and hide the agent cursor. Lands even while a script holds the lease. Owner Pause and client revoke do the same. Requires pc:input (or pc:control).",
		"inputSchema": schema(nil, map[string]any{}),
	},
}

// mcpInstructions names the current network mode first, in plain words.
func (a *App) mcpInstructions() string {
	if a.mode == modeTailnet {
		return "Current network mode: Tailnet Only. Direct on port 443 only; no Funnel/cloud route. " + mcpInstructionsBase
	}
	return "Current network mode: Public Funnel. Relay on port 443; direct endpoints in pc_status.transport. " + mcpInstructionsBase
}
