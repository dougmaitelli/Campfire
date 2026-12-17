package main

import "github.com/dougmaitelli/Campfire/plugins/sdk"

func main() {}

//export handle
func handle() int32 { return sdk.Run(remember) }

func remember() int32 {
	var id [256]byte
	n := sdk.Read("event.id", id[:])
	if n <= 0 || n > len(id) || !sdk.Put("last_backup", id[:n]) {
		return sdk.Failed
	}
	return sdk.OK
}
