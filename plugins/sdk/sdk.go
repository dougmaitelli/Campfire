// Package sdk binds Campfire's WebAssembly API v1 for TinyGo's wasm-unknown target.
package sdk

import "unsafe"

// Handler results. The host decides whether an external request is safe to retry.
const (
	OK     = 0
	Failed = 1
	Retry  = 2
)

// Campfire calls only handle, not the TinyGo reactor's _initialize export.
// Initialize the heap and Go packages inside the invocation, never on load.
//
//export _initialize
func initialize()

// Run must be the first operation in the exported handle function.
func Run(handler func() int32) int32 {
	initialize()
	return handler()
}

const (
	Missing = -1
	Invalid = -2
)

//go:wasmimport campfire read
func read(key *byte, keyLen uint32, out *byte, capacity uint32) int32

// Read returns the full size, Missing or Invalid. No bytes are copied if the
// value does not fit. Use a nil buffer to query the size.
// For trigger.kind "webhook", read action.id, action.server_id, action.run_id,
// webhook.delivery_id and webhook.body (original JSON bytes, up to 64 KiB).
// The signing key and request headers are never available.
// server.metrics, server.settings and server.game_state are JSON snapshots.
// In server.metrics, disk_accounting accompanies disk_bytes when available.
// A missing player count is not zero. Read server.game_state.players and
// server.game_state.capacity as decimal text, or server.game_state.fields.<key>
// as a JSON value. All game state keys require the same servers.game_state grant.
func Read(key string, out []byte) int {
	return int(read(unsafe.StringData(key), uint32(len(key)), unsafe.SliceData(out), uint32(len(out))))
}

//go:wasmimport campfire put
func put(key *byte, keyLen uint32, value *byte, size uint32) int32

// Put writes a private storage key. An empty value deletes it.
func Put(key string, value []byte) bool {
	return put(unsafe.StringData(key), uint32(len(key)), unsafe.SliceData(value), uint32(len(value))) == 0
}

//go:wasmimport campfire notify
func notify(title *byte, titleLen uint32, body *byte, bodyLen uint32) int32

// Notify stages one plain-text notification for this server's viewers on success.
// Requires notifications.send. Invalid text or a second call fails the invocation.
// Title and body must be nonblank and at most 128 and 1024 UTF-8 bytes respectively.
func Notify(title, body string) bool {
	return notify(unsafe.StringData(title), uint32(len(title)), unsafe.StringData(body), uint32(len(body))) == 0
}

// Server operations share one slot per invocation. A true result means staged,
// not executed. The panel considers the request only if the handler succeeds.

//go:wasmimport campfire server_start
func serverStart() int32

// StartServer requests a start on the triggering server. Requires servers.power.
func StartServer() bool { return serverStart() == 0 }

//go:wasmimport campfire server_stop
func serverStop() int32

// StopServer requests a graceful stop. Requires servers.power.
func StopServer() bool { return serverStop() == 0 }

//go:wasmimport campfire server_restart
func serverRestart() int32

// RestartServer requests a restart. Requires servers.power.
func RestartServer() bool { return serverRestart() == 0 }

//go:wasmimport campfire server_kill
func serverKill() int32

// ForceStopServer requests an immediate stop, risking loss of unsaved data.
// Requires servers.power.
func ForceStopServer() bool { return serverKill() == 0 }

//go:wasmimport campfire server_backup
func serverBackup() int32

// BackupServer requests a full backup without stopping. Requires servers.backup.
func BackupServer() bool { return serverBackup() == 0 }

//go:wasmimport campfire header
func header(name *byte, nameLen uint32, value *byte, valueLen uint32) int32

// Header stages a header for the next HTTP call only. Rejection blocks further requests.
func Header(name, value string) bool {
	return header(unsafe.StringData(name), uint32(len(name)), unsafe.StringData(value), uint32(len(value))) == 0
}

// Method identifies an HTTPS request in API v1.
type Method uint32

const (
	GET  Method = 1
	POST Method = 2
	PUT  Method = 3
)

//go:wasmimport campfire http
func http(method Method, url *byte, urlLen uint32, body *byte, bodyLen uint32, out *byte, capacity uint32, size *uint32) int32

// HTTP makes one of up to five requests per invocation. Only a 2xx response
// permits another request. All calls share 1 MiB of bodies in each direction.
// The status is -1 on failure.
// The response is copied only if its full size fits in out. Use nil to discard it.
func HTTP(method Method, url string, body, out []byte) (status, size int) {
	var n uint32
	code := http(method, unsafe.StringData(url), uint32(len(url)), unsafe.SliceData(body), uint32(len(body)), unsafe.SliceData(out), uint32(len(out)), &n)
	return int(code), int(n)
}
