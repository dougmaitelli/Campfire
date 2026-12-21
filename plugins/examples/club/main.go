package main

import "github.com/dougmaitelli/Campfire/plugins/sdk"

func main() {}

//export handle
func handle() int32 { return sdk.Run(invite) }

func invite() int32 {
	var name [256]byte
	n := sdk.Read("server.name", name[:])
	if n <= 0 || n > len(name) {
		return sdk.Failed
	}
	if !sdk.Notify("Looking for players", "Join the game on "+string(name[:n])+".") {
		return sdk.Failed
	}
	return sdk.OK
}
