package main

import "github.com/dougmaitelli/Campfire/plugins/sdk"

func main() {}

//export handle
func handle() int32 { return sdk.Run(digest) }

func text(key string, out []byte) string {
	n := sdk.Read(key, out)
	if n <= 0 || n > len(out) {
		return ""
	}
	return string(out[:n])
}

func digest() int32 {
	var buf [256]byte
	// The server ID is the entire storage key. Never truncate long IDs:
	// that could mix records belonging to different servers.
	switch text("trigger.kind", buf[:]) {
	case "event":
		server := text("event.server_id", buf[:128])
		n := sdk.Read("event.id", buf[:])
		if server == "" || n <= 0 || n > len(buf) || !sdk.Put(server, buf[:n]) {
			return sdk.Failed
		}
		return sdk.OK
	case "schedule", "manual":
		if text("action.id", buf[:]) == "report" {
			return report(text("action.server_id", buf[:128]))
		}
	}
	return sdk.Failed
}

func report(server string) int32 {
	var buf [256]byte
	topic := text("setting.topic", buf[:64])
	token := text("setting.token", buf[:])
	if server == "" || topic == "" || token == "" {
		return sdk.Failed
	}
	// Restrict the topic to a single URL path segment.
	for _, c := range topic {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '-', c == '_':
		default:
			return sdk.Failed
		}
	}

	latest := "none observed"
	n := sdk.Read("storage."+server, buf[:])
	if n > 0 && n <= len(buf) {
		latest = string(buf[:n])
	} else if n != sdk.Missing {
		return sdk.Failed
	}
	if !sdk.Header("Authorization", "Bearer "+token) || !sdk.Header("Content-Type", "text/plain; charset=utf-8") {
		return sdk.Failed
	}
	body := []byte("[" + server + "] Last successful backup event: " + latest)
	status, _ := sdk.HTTP(sdk.POST, "https://ntfy.sh/"+topic, body, nil)
	switch {
	case status == 429:
		return sdk.Retry
	case status >= 200 && status < 300:
		return sdk.OK
	default:
		return sdk.Failed
	}
}
