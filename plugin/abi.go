package main

/*
#include "abi.h"
*/
import "C"

import (
	"encoding/json"
	"unsafe"
)

//export cliproxy_plugin_init
func cliproxy_plugin_init(host *C.cliproxy_host_api, plugin *C.cliproxy_plugin_api) C.int {
	if plugin == nil || host == nil || host.abi_version < 1 {
		return 1
	}
	plugin.abi_version = 1
	plugin.call = C.cliproxy_plugin_call_fn(C.cliproxyPluginCall)
	plugin.free_buffer = C.cliproxy_plugin_free_fn(C.cliproxyPluginFree)
	plugin.shutdown = C.cliproxy_plugin_shutdown_fn(C.cliproxyPluginShutdown)
	return 0
}

//export cliproxyPluginCall
func cliproxyPluginCall(method *C.char, request *C.uint8_t, n C.size_t, out *C.cliproxy_buffer) (status C.int) {
	if out == nil {
		return 1
	}
	out.ptr, out.len = nil, 0
	if method == nil || n > 4<<20 || (n > 0 && request == nil) {
		return 1
	}
	defer func() {
		if recover() != nil {
			status = 1
		}
	}()
	var body []byte
	if n > 0 {
		body = C.GoBytes(unsafe.Pointer(request), C.int(n))
	}
	result, err := dispatch(C.GoString(method), body)
	response := map[string]any{"ok": true, "result": result}
	if err != nil {
		response = map[string]any{
			"ok": false, "error": map[string]string{"code": "plugin_error", "message": err.Error()},
		}
	}
	raw, err := json.Marshal(response)
	if err != nil {
		return 1
	}
	out.ptr = C.CBytes(raw)
	out.len = C.size_t(len(raw))
	return 0
}

//export cliproxyPluginFree
func cliproxyPluginFree(ptr unsafe.Pointer, n C.size_t) {
	C.free(ptr)
}

//export cliproxyPluginShutdown
func cliproxyPluginShutdown() {
	shutdown()
}
